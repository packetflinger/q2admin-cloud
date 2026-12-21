// Player ignore lists: names, such as spectator bots, that a user doesn't want
// counted as players on their servers.

package backend

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/packetflinger/q2admind/frontend"
)

const (
	maxIgnoredPlayers = 100 // names per user
	maxIgnoredName    = 15  // characters per name
)

// ignoredPlayers is each user's ignore list, by email, as saved in the
// player_ignore table. It's read with frontends locked, so never lock a
// frontend while holding mu.
var ignoredPlayers = struct {
	mu    sync.RWMutex
	names map[string][]string
}{names: map[string][]string{}}

// loadIgnoredPlayers reads every user's ignore list from the database.
func loadIgnoredPlayers() error {
	rows, err := db.Handle.Query("SELECT owner, name FROM player_ignore ORDER BY rowid")
	if err != nil {
		return fmt.Errorf("reading player ignore lists: %v", err)
	}
	defer rows.Close()
	names := map[string][]string{}
	for rows.Next() {
		var owner, name string
		if err := rows.Scan(&owner, &name); err != nil {
			return fmt.Errorf("reading player ignore lists: %v", err)
		}
		names[owner] = append(names[owner], name)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("reading player ignore lists: %v", err)
	}
	ignoredPlayers.mu.Lock()
	ignoredPlayers.names = names
	ignoredPlayers.mu.Unlock()
	return nil
}

// IgnoredPlayers is owner's ignore list.
func IgnoredPlayers(owner string) []string {
	ignoredPlayers.mu.RLock()
	defer ignoredPlayers.mu.RUnlock()
	return slices.Clone(ignoredPlayers.names[owner])
}

// isIgnored says whether name is on owner's ignore list, ignoring case.
func isIgnored(owner, name string) bool {
	ignoredPlayers.mu.RLock()
	defer ignoredPlayers.mu.RUnlock()
	return slices.ContainsFunc(ignoredPlayers.names[owner], func(n string) bool { return strings.EqualFold(n, name) })
}

// parseIgnoreList splits a list of names separated by commas or newlines,
// trimming spaces and dropping empty and repeated names.
func parseIgnoreList(text string) ([]string, error) {
	var names []string
	for _, n := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		n = strings.TrimSpace(n)
		if n == "" || slices.ContainsFunc(names, func(o string) bool { return strings.EqualFold(o, n) }) {
			continue
		}
		if utf8.RuneCountInString(n) > maxIgnoredName || strings.ContainsFunc(n, unicode.IsControl) {
			return nil, fmt.Errorf("names are up to %d characters: %q", maxIgnoredName, n)
		}
		names = append(names, n)
	}
	if len(names) > maxIgnoredPlayers {
		return nil, fmt.Errorf("up to %d names", maxIgnoredPlayers)
	}
	return names, nil
}

// SetIgnoredPlayers replaces owner's ignore list with the names in text (see
// parseIgnoreList). An empty text clears it.
func SetIgnoredPlayers(owner, text string) error {
	names, err := parseIgnoreList(text)
	if err != nil {
		return err
	}
	tx, err := db.Handle.Begin()
	if err != nil {
		log.Printf("error saving %q's ignore list: %v\n", owner, err)
		return errors.New("unable to save your ignore list, try again")
	}
	defer tx.Rollback()
	_, err = tx.Exec("DELETE FROM player_ignore WHERE owner = ?", owner)
	for _, n := range names {
		if err == nil {
			_, err = tx.Exec("INSERT INTO player_ignore (owner, name) VALUES (?, ?)", owner, n)
		}
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		log.Printf("error saving %q's ignore list: %v\n", owner, err)
		return errors.New("unable to save your ignore list, try again")
	}
	ignoredPlayers.mu.Lock()
	ignoredPlayers.names[owner] = names
	ignoredPlayers.mu.Unlock()
	return nil
}

// ignoreFilter is SQL to add to a query's WHERE that leaves out rows of the
// player table (as p) whose name is on the ignore list of the owner of the
// server they were on, with its arguments. It's "" with no names to leave
// out. It locks each frontend briefly.
func ignoreFilter(fes []*frontend.Frontend) (string, []any) {
	var rows []string
	var args []any
	for _, fe := range fes {
		fe.Mu.Lock()
		server, owner := fe.Name, fe.Owner
		fe.Mu.Unlock()
		for _, n := range IgnoredPlayers(owner) {
			rows = append(rows, "(?, ?)")
			args = append(args, server, n)
		}
	}
	if len(rows) == 0 {
		return "", nil
	}
	return " AND NOT EXISTS (SELECT 1 FROM (VALUES " + strings.Join(rows, ", ") +
		") AS i WHERE i.column1 = p.server AND i.column2 = p.name COLLATE NOCASE)", args
}
