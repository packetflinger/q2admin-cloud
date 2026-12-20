// Maplists are users' lists of maps for their servers to play in turn. When
// a map ends ("Timelimit hit." or "Fraglimit hit."), a server with a maplist
// is sent to the next map that suits its player count, with that map's
// dmflags, fraglimit and timelimit overrides. The server's own values are
// saved before the first override and put back when a later map doesn't
// override them. A maplist can be used by several servers; each server keeps
// its own place in it.
package backend

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/packetflinger/q2admind/frontend"
)

// Maplist is one of a user's maplists.
type Maplist struct {
	ID      int64
	UUID    string
	Name    string
	Entries []MaplistEntry // in play order
}

// MaplistEntry is one map in a maplist. Each override and player limit is
// off at 0.
type MaplistEntry struct {
	ID         int64
	Name       string // the map, like "q2dm1"
	Flags      int    // dmflags
	MinPlayers int    // skipped with fewer players
	MaxPlayers int    // skipped with more players
	Fraglimit  int
	Timelimit  int // minutes
}

// ServerMaplist is a server's maplist and its place in it.
type ServerMaplist struct {
	MaplistID int64 // 0 for none
	EntryID   int64 // the map playing now, 0 before the first change
	Wraps     int   // times it went past the end of the list
	// The server's own values from before the maplist overrode them, in
	// maplistCvars order. Invalid when that cvar isn't overridden.
	Saved [3]sql.NullString
}

// maplistDelay is how long after a map ends ("Timelimit hit.") the next map
// is started, so players see the scores first.
var maplistDelay = 5 * time.Second

// maplistCvars are the cvars a maplist entry can override, in the order
// their commands are sent.
var maplistCvars = [3]string{"timelimit", "fraglimit", "dmflags"}

// overrides returns e's values for maplistCvars.
func (e MaplistEntry) overrides() [3]int {
	return [3]int{e.Timelimit, e.Fraglimit, e.Flags}
}

// validMaplistName checks a maplist's name: any text, 1 to 64 characters.
func validMaplistName(name string) error {
	n := utf8.RuneCountInString(name)
	if n == 0 || n > 64 || strings.ContainsFunc(name, func(r rune) bool { return r < ' ' }) {
		return errors.New("maplist names are 1-64 characters")
	}
	return nil
}

// validMaplistEntry checks an entry before it's saved. The map name is sent
// in a console command, so it's held to the same rules as a map change.
func validMaplistEntry(e MaplistEntry) error {
	if !mapNameRE.MatchString(e.Name) {
		return errors.New("map names can only contain letters, numbers, dashes, underscores and slashes")
	}
	if e.Flags < 0 || e.MinPlayers < 0 || e.MaxPlayers < 0 || e.Fraglimit < 0 || e.Timelimit < 0 {
		return errors.New("numbers can't be negative")
	}
	if e.MinPlayers > 0 && e.MaxPlayers > 0 && e.MinPlayers > e.MaxPlayers {
		return errors.New("the minimum players can't be more than the maximum")
	}
	return nil
}

// MyMaplists returns owner's maplists with their entries, sorted by name.
func MyMaplists(owner string) ([]*Maplist, error) {
	rows, err := db.Handle.Query("SELECT id, uuid, name FROM maplist WHERE owner = ? ORDER BY name COLLATE NOCASE, id", owner)
	if err != nil {
		return nil, fmt.Errorf("error selecting maplists: %v", err)
	}
	defer rows.Close()
	var lists []*Maplist
	for rows.Next() {
		ml := &Maplist{}
		if err := rows.Scan(&ml.ID, &ml.UUID, &ml.Name); err != nil {
			return nil, fmt.Errorf("error scanning maplists: %v", err)
		}
		lists = append(lists, ml)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, ml := range lists {
		if ml.Entries, err = maplistEntries(ml.ID); err != nil {
			return nil, err
		}
	}
	return lists, nil
}

// errNoMaplist is returned for a maplist that doesn't exist or isn't the
// user's.
var errNoMaplist = errors.New("no such maplist")

// MyMaplist returns owner's maplist with this UUID, with its entries.
// Someone else's maplist is reported as not found.
func MyMaplist(owner, id string) (*Maplist, error) {
	ml := &Maplist{}
	err := db.Handle.QueryRow("SELECT id, uuid, name FROM maplist WHERE uuid = ? AND owner = ?", id, owner).Scan(&ml.ID, &ml.UUID, &ml.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNoMaplist
	}
	if err != nil {
		return nil, fmt.Errorf("error selecting maplist: %v", err)
	}
	if ml.Entries, err = maplistEntries(ml.ID); err != nil {
		return nil, err
	}
	return ml, nil
}

// maplistByID returns any user's maplist. It's for showing a server's
// maplist to the people who can see that server.
func maplistByID(id int64) (*Maplist, error) {
	ml := &Maplist{ID: id}
	err := db.Handle.QueryRow("SELECT uuid, name FROM maplist WHERE id = ?", id).Scan(&ml.UUID, &ml.Name)
	if err != nil {
		return nil, fmt.Errorf("error selecting maplist %d: %v", id, err)
	}
	if ml.Entries, err = maplistEntries(id); err != nil {
		return nil, err
	}
	return ml, nil
}

// maplistEntries returns a maplist's entries in play order.
func maplistEntries(listID int64) ([]MaplistEntry, error) {
	rows, err := db.Handle.Query(`
		SELECT id, name, flags, min_players, max_players, fraglimit, timelimit
		FROM maplist_entry WHERE maplist_id = ? ORDER BY position, id`, listID)
	if err != nil {
		return nil, fmt.Errorf("error selecting maplist entries: %v", err)
	}
	defer rows.Close()
	var entries []MaplistEntry
	for rows.Next() {
		var e MaplistEntry
		if err := rows.Scan(&e.ID, &e.Name, &e.Flags, &e.MinPlayers, &e.MaxPlayers, &e.Fraglimit, &e.Timelimit); err != nil {
			return nil, fmt.Errorf("error scanning maplist entries: %v", err)
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

// CreateMaplist adds an empty maplist for owner and returns its UUID.
func CreateMaplist(owner, name string) (string, error) {
	name = strings.TrimSpace(name)
	if err := validMaplistName(name); err != nil {
		return "", err
	}
	id := uuid.NewString()
	if _, err := db.Handle.Exec("INSERT INTO maplist (uuid, owner, name) VALUES (?, ?, ?)", id, owner, name); err != nil {
		return "", fmt.Errorf("error creating maplist: %v", err)
	}
	return id, nil
}

// RenameMaplist changes the name of one of owner's maplists.
func RenameMaplist(owner, id, name string) error {
	name = strings.TrimSpace(name)
	if err := validMaplistName(name); err != nil {
		return err
	}
	ml, err := MyMaplist(owner, id)
	if err != nil {
		return err
	}
	if _, err := db.Handle.Exec("UPDATE maplist SET name = ? WHERE id = ?", name, ml.ID); err != nil {
		return fmt.Errorf("error renaming maplist: %v", err)
	}
	return nil
}

// DeleteMaplist removes one of owner's maplists and its entries. Servers
// using it stop changing maps; their saved cvar values are kept.
func DeleteMaplist(owner, id string) error {
	ml, err := MyMaplist(owner, id)
	if err != nil {
		return err
	}
	tx, err := db.Handle.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM maplist_entry WHERE maplist_id = ?", ml.ID); err != nil {
		return fmt.Errorf("error deleting maplist entries: %v", err)
	}
	if _, err := tx.Exec("UPDATE frontend_maplist SET maplist_id = 0, entry_id = 0, wraps = 0 WHERE maplist_id = ?", ml.ID); err != nil {
		return fmt.Errorf("error removing maplist from servers: %v", err)
	}
	if _, err := tx.Exec("DELETE FROM maplist WHERE id = ?", ml.ID); err != nil {
		return fmt.Errorf("error deleting maplist: %v", err)
	}
	return tx.Commit()
}

// AddMaplistEntry adds e to the end of one of owner's maplists.
func AddMaplistEntry(owner, id string, e MaplistEntry) error {
	return addMaplistEntries(owner, id, []MaplistEntry{e})
}

// ImportMaps adds the maps named in text, separated by commas or newlines, to
// the end of one of owner's maplists with no overrides or player limits. It
// returns how many it added: all of them, or none if any name is invalid.
func ImportMaps(owner, id, text string) (int, error) {
	var entries []MaplistEntry
	var bad []string
	for _, name := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		name = cleanMapName(name)
		if name == "" {
			continue
		}
		if !mapNameRE.MatchString(name) {
			bad = append(bad, strconv.Quote(name))
		}
		entries = append(entries, MaplistEntry{Name: name})
	}
	if len(bad) > 0 {
		return 0, fmt.Errorf("nothing was imported, these aren't valid map names: %s", strings.Join(bad, ", "))
	}
	if len(entries) == 0 {
		return 0, errors.New("enter at least one map name")
	}
	return len(entries), addMaplistEntries(owner, id, entries)
}

// cleanMapName trims spaces and a .bsp extension from a typed map name.
func cleanMapName(name string) string {
	return strings.TrimSuffix(strings.TrimSpace(name), ".bsp")
}

// addMaplistEntries adds entries to the end of one of owner's maplists, all
// or none.
func addMaplistEntries(owner, id string, entries []MaplistEntry) error {
	for _, e := range entries {
		if err := validMaplistEntry(e); err != nil {
			return err
		}
	}
	ml, err := MyMaplist(owner, id)
	if err != nil {
		return err
	}
	tx, err := db.Handle.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, e := range entries {
		_, err = tx.Exec(`
			INSERT INTO maplist_entry (maplist_id, position, name, flags, min_players, max_players, fraglimit, timelimit)
			VALUES (?, (SELECT COALESCE(MAX(position), -1) + 1 FROM maplist_entry WHERE maplist_id = ?), ?, ?, ?, ?, ?, ?)`,
			ml.ID, ml.ID, e.Name, e.Flags, e.MinPlayers, e.MaxPlayers, e.Fraglimit, e.Timelimit)
		if err != nil {
			return fmt.Errorf("error adding map: %v", err)
		}
	}
	return tx.Commit()
}

// UpdateMaplistEntry saves changes to entry e.ID of one of owner's maplists.
func UpdateMaplistEntry(owner, id string, e MaplistEntry) error {
	if err := validMaplistEntry(e); err != nil {
		return err
	}
	ml, err := MyMaplist(owner, id)
	if err != nil {
		return err
	}
	res, err := db.Handle.Exec(`
		UPDATE maplist_entry SET name = ?, flags = ?, min_players = ?, max_players = ?, fraglimit = ?, timelimit = ?
		WHERE id = ? AND maplist_id = ?`,
		e.Name, e.Flags, e.MinPlayers, e.MaxPlayers, e.Fraglimit, e.Timelimit, e.ID, ml.ID)
	return entryChanged(res, err, "updating")
}

// DeleteMaplistEntry removes an entry from one of owner's maplists.
func DeleteMaplistEntry(owner, id string, entryID int64) error {
	ml, err := MyMaplist(owner, id)
	if err != nil {
		return err
	}
	res, err := db.Handle.Exec("DELETE FROM maplist_entry WHERE id = ? AND maplist_id = ?", entryID, ml.ID)
	return entryChanged(res, err, "removing")
}

// entryChanged reports an entry update's error, or that the entry wasn't in
// the maplist.
func entryChanged(res sql.Result, err error, doing string) error {
	if err != nil {
		return fmt.Errorf("error %s map: %v", doing, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("no such map in this maplist")
	}
	return nil
}

// ReorderMaplist puts one of owner's maplists in the order of ids, which
// must list each of its entries once.
func ReorderMaplist(owner, id string, ids []int64) error {
	ml, err := MyMaplist(owner, id)
	if err != nil {
		return err
	}
	if len(ids) != len(ml.Entries) {
		return errors.New("the new order doesn't match the maplist")
	}
	have := map[int64]bool{}
	for _, e := range ml.Entries {
		have[e.ID] = true
	}
	for _, i := range ids {
		if !have[i] {
			return errors.New("the new order doesn't match the maplist")
		}
		delete(have, i) // so a repeated ID fails
	}
	tx, err := db.Handle.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for pos, i := range ids {
		if _, err := tx.Exec("UPDATE maplist_entry SET position = ? WHERE id = ? AND maplist_id = ?", pos, i, ml.ID); err != nil {
			return fmt.Errorf("error reordering maplist: %v", err)
		}
	}
	return tx.Commit()
}

// MoveMaplistEntry moves an entry of one of owner's maplists one place up
// (delta -1) or down (delta 1). Moving past either end does nothing.
func MoveMaplistEntry(owner, id string, entryID int64, delta int) error {
	ml, err := MyMaplist(owner, id)
	if err != nil {
		return err
	}
	ids := make([]int64, len(ml.Entries))
	at := -1
	for i, e := range ml.Entries {
		ids[i] = e.ID
		if e.ID == entryID {
			at = i
		}
	}
	if at < 0 {
		return errors.New("no such map in this maplist")
	}
	to := at + delta
	if to < 0 || to >= len(ids) {
		return nil
	}
	ids[at], ids[to] = ids[to], ids[at]
	return ReorderMaplist(owner, id, ids)
}

// serverMaplist returns a server's maplist state. A server that never had
// a maplist gets the zero value.
func serverMaplist(feID int) (*ServerMaplist, error) {
	s := &ServerMaplist{}
	err := db.Handle.QueryRow(`
		SELECT maplist_id, entry_id, wraps, saved_timelimit, saved_fraglimit, saved_dmflags
		FROM frontend_maplist WHERE frontend_id = ?`, feID).
		Scan(&s.MaplistID, &s.EntryID, &s.Wraps, &s.Saved[0], &s.Saved[1], &s.Saved[2])
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("error selecting server maplist: %v", err)
	}
	return s, nil
}

// saveServerMaplist saves a server's place in its maplist and its saved
// cvar values.
func saveServerMaplist(feID int, s *ServerMaplist) error {
	_, err := db.Handle.Exec(`
		UPDATE frontend_maplist SET entry_id = ?, wraps = ?, saved_timelimit = ?, saved_fraglimit = ?, saved_dmflags = ?
		WHERE frontend_id = ?`, s.EntryID, s.Wraps, s.Saved[0], s.Saved[1], s.Saved[2], feID)
	if err != nil {
		return fmt.Errorf("error saving server maplist: %v", err)
	}
	return nil
}

// SetServerMaplist makes one of owner's maplists (by UUID) a server's
// maplist, or removes the server's maplist when listID is "". A new maplist
// starts from the top; choosing the same one again keeps the server's
// place. Saved cvar values are kept either way.
func SetServerMaplist(owner string, feID int, listID string) error {
	if listID == "" {
		if _, err := db.Handle.Exec("UPDATE frontend_maplist SET maplist_id = 0, entry_id = 0, wraps = 0 WHERE frontend_id = ?", feID); err != nil {
			return fmt.Errorf("error removing server maplist: %v", err)
		}
		return nil
	}
	ml, err := MyMaplist(owner, listID)
	if err != nil {
		return err
	}
	_, err = db.Handle.Exec(`
		INSERT INTO frontend_maplist (frontend_id, maplist_id) VALUES (?, ?)
		ON CONFLICT (frontend_id) DO UPDATE SET maplist_id = excluded.maplist_id, entry_id = 0, wraps = 0
		WHERE maplist_id != excluded.maplist_id`, feID, ml.ID)
	if err != nil {
		return fmt.Errorf("error setting server maplist: %v", err)
	}
	return nil
}

// nextMap picks the entry to play after the one with ID current, for this
// many players: the first one after it whose player limits allow them,
// going round to the top. If none do, it's simply the next one. When
// current isn't in the list (the first change, or it was removed) it starts
// from the top. wrapped is whether it went past the end. ok is false for an
// empty list.
func nextMap(entries []MaplistEntry, current int64, players int) (next MaplistEntry, wrapped, ok bool) {
	if len(entries) == 0 {
		return MaplistEntry{}, false, false
	}
	at := -1
	for i, e := range entries {
		if e.ID == current {
			at = i
		}
	}
	for step := 1; step <= len(entries); step++ {
		e := entries[(at+step)%len(entries)]
		if (e.MinPlayers == 0 || players >= e.MinPlayers) && (e.MaxPlayers == 0 || players <= e.MaxPlayers) {
			return e, at+step >= len(entries), true
		}
	}
	return entries[(at+1)%len(entries)], at+1 >= len(entries), true
}

// mapChangeCommands returns the console commands that start e: a "set" for
// each cvar it overrides, then gamemap. Before a cvar is first overridden
// its current value (from vars, the server's serverinfo) is kept in saved;
// a saved value is set again, and forgotten, once a map doesn't override
// that cvar.
func mapChangeCommands(e MaplistEntry, saved *[3]sql.NullString, vars map[string]string) []string {
	var cmds []string
	for i, v := range e.overrides() {
		name := maplistCvars[i]
		switch {
		case v > 0:
			if cur, known := vars[name]; known && !saved[i].Valid {
				saved[i] = sql.NullString{String: cur, Valid: true}
			}
			cmds = append(cmds, fmt.Sprintf("set %s %d", name, v))
		case saved[i].Valid:
			cmds = append(cmds, fmt.Sprintf("set %s %s", name, saved[i].String))
			saved[i] = sql.NullString{}
		}
	}
	return append(cmds, "gamemap "+e.Name)
}

// advanceMaplist sends fe to the next map in its maplist, if it has one,
// and saves its new place. Call it without fe.Mu held.
func advanceMaplist(fe *frontend.Frontend) error {
	fe.Mu.Lock()
	id, players, vars := fe.ID, playersOnline(fe), maps.Clone(fe.ServerVars)
	fe.Mu.Unlock()
	st, err := serverMaplist(id)
	if err != nil || st.MaplistID == 0 {
		return err
	}
	entries, err := maplistEntries(st.MaplistID)
	if err != nil {
		return err
	}
	next, wrapped, ok := nextMap(entries, st.EntryID, players)
	if !ok {
		return nil
	}
	cmds := mapChangeCommands(next, &st.Saved, vars)

	fe.Mu.Lock()
	up := fe.Connected && fe.Trusted
	if up {
		fe.ConsoleBroadcast(Font([]int{ColorBrightCyan}, "maplist: next map "+next.Name))
		for _, c := range cmds {
			ConsoleCommand(fe, c, "")
		}
		SendMessages(fe)
		fe.Log.Printf("maplist: %s\n", strings.Join(cmds, "; "))
	}
	fe.Mu.Unlock()
	if !up {
		return errors.New("server went offline before the map change")
	}
	st.EntryID = next.ID
	if wrapped {
		st.Wraps++
	}
	return saveServerMaplist(id, st)
}
