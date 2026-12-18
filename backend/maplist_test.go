package backend

import (
	"database/sql"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/packetflinger/q2admind/database"
)

// maplistTestSetup gives the test a fresh database.
func maplistTestSetup(t *testing.T) {
	t.Helper()
	d, err := database.Open(filepath.Join(t.TempDir(), "q2a.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	saved := db
	t.Cleanup(func() { d.Handle.Close(); db = saved })
	db = d
}

// entryNames lists a maplist's map names in order.
func entryNames(t *testing.T, owner, id string) []string {
	t.Helper()
	ml, err := MyMaplist(owner, id)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range ml.Entries {
		names = append(names, e.Name)
	}
	return names
}

func TestMaplists(t *testing.T) {
	maplistTestSetup(t)
	owner, other := "admin@example.com", "other@example.com"

	if _, err := CreateMaplist(owner, "  "); err == nil {
		t.Error("blank maplist name accepted")
	}
	id, err := CreateMaplist(owner, "  Weekend DM ")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"q2dm1", "q2dm2", "q2dm3"} {
		if err := AddMaplistEntry(owner, id, MaplistEntry{Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []MaplistEntry{
		{Name: "q2dm1;quit"},
		{Name: ""},
		{Name: "q2dm1", Timelimit: -1},
		{Name: "q2dm1", MinPlayers: 8, MaxPlayers: 4},
	} {
		if err := AddMaplistEntry(owner, id, bad); err == nil {
			t.Errorf("AddMaplistEntry(%+v) accepted", bad)
		}
	}
	if err := AddMaplistEntry(other, id, MaplistEntry{Name: "q2dm8"}); err == nil {
		t.Error("added a map to someone else's maplist")
	}

	ml, err := MyMaplist(owner, id)
	if err != nil || ml.Name != "Weekend DM" || len(ml.Entries) != 3 {
		t.Fatalf("MyMaplist = %+v, %v", ml, err)
	}
	if _, err := MyMaplist(other, id); err == nil {
		t.Error("someone else could read the maplist")
	}
	first, second, third := ml.Entries[0].ID, ml.Entries[1].ID, ml.Entries[2].ID

	// reordering
	if err := ReorderMaplist(owner, id, []int64{third, first, second}); err != nil {
		t.Fatal(err)
	}
	if got := entryNames(t, owner, id); !slices.Equal(got, []string{"q2dm3", "q2dm1", "q2dm2"}) {
		t.Errorf("after reorder: %v", got)
	}
	for _, bad := range [][]int64{{third, first}, {third, first, first}, {third, first, 9999}} {
		if err := ReorderMaplist(owner, id, bad); err == nil {
			t.Errorf("ReorderMaplist(%v) accepted", bad)
		}
	}
	if err := ReorderMaplist(other, id, []int64{first, second, third}); err == nil {
		t.Error("reordered someone else's maplist")
	}
	MoveMaplistEntry(owner, id, third, 1)  // q2dm3 down one
	MoveMaplistEntry(owner, id, second, 1) // already last
	if got := entryNames(t, owner, id); !slices.Equal(got, []string{"q2dm1", "q2dm3", "q2dm2"}) {
		t.Errorf("after moves: %v", got)
	}

	// editing and removing entries
	if err := UpdateMaplistEntry(owner, id, MaplistEntry{ID: first, Name: "q2dm1", Timelimit: 15}); err != nil {
		t.Fatal(err)
	}
	if ml, _ := MyMaplist(owner, id); ml.Entries[0].Timelimit != 15 {
		t.Errorf("update not saved: %+v", ml.Entries[0])
	}
	otherID, _ := CreateMaplist(other, "theirs")
	if err := UpdateMaplistEntry(other, otherID, MaplistEntry{ID: first, Name: "q2dm8"}); err == nil {
		t.Error("changed an entry through someone else's maplist")
	}
	if err := DeleteMaplistEntry(other, otherID, first); err == nil {
		t.Error("removed an entry through someone else's maplist")
	}
	if err := DeleteMaplistEntry(owner, id, third); err != nil {
		t.Fatal(err)
	}
	if got := entryNames(t, owner, id); !slices.Equal(got, []string{"q2dm1", "q2dm2"}) {
		t.Errorf("after delete: %v", got)
	}

	if err := RenameMaplist(owner, id, "Weeknight"); err != nil {
		t.Fatal(err)
	}
	if err := RenameMaplist(other, id, "mine now"); err == nil {
		t.Error("renamed someone else's maplist")
	}
	lists, err := MyMaplists(owner)
	if err != nil || len(lists) != 1 || lists[0].Name != "Weeknight" || len(lists[0].Entries) != 2 {
		t.Fatalf("MyMaplists = %+v, %v", lists, err)
	}
}

func TestServerMaplist(t *testing.T) {
	maplistTestSetup(t)
	owner := "admin@example.com"
	a, _ := CreateMaplist(owner, "a")
	b, _ := CreateMaplist(owner, "b")
	theirs, _ := CreateMaplist("other@example.com", "theirs")

	if err := SetServerMaplist(owner, 7, theirs); err == nil {
		t.Error("used someone else's maplist")
	}
	if err := SetServerMaplist(owner, 7, a); err != nil {
		t.Fatal(err)
	}
	st, _ := serverMaplist(7)
	st.EntryID, st.Wraps, st.Saved[0] = 42, 3, sql.NullString{String: "20", Valid: true}
	saveServerMaplist(7, st)

	SetServerMaplist(owner, 7, a) // the same list keeps the place
	if st, _ := serverMaplist(7); st.EntryID != 42 || st.Wraps != 3 {
		t.Errorf("re-choosing the same list reset it: %+v", st)
	}
	SetServerMaplist(owner, 7, b) // a new list starts over
	if st, _ := serverMaplist(7); st.EntryID != 0 || st.Wraps != 0 || st.Saved[0].String != "20" {
		t.Errorf("after switching lists: %+v", st)
	}
	SetServerMaplist(owner, 7, "")
	if st, _ := serverMaplist(7); st.MaplistID != 0 || st.Saved[0].String != "20" {
		t.Errorf("after removing the list: %+v", st)
	}

	SetServerMaplist(owner, 7, b)
	if err := DeleteMaplist(owner, b); err != nil {
		t.Fatal(err)
	}
	if st, _ := serverMaplist(7); st.MaplistID != 0 {
		t.Errorf("deleted maplist still set on the server: %+v", st)
	}
	if st, _ := serverMaplist(8); st.MaplistID != 0 {
		t.Errorf("a server without a maplist: %+v", st)
	}
}

func TestNextMap(t *testing.T) {
	entries := []MaplistEntry{
		{ID: 1, Name: "q2dm1"},
		{ID: 2, Name: "q2dm2", MinPlayers: 4},
		{ID: 3, Name: "q2dm3", MaxPlayers: 2},
	}
	tests := []struct {
		current     int64
		players     int
		want        int64
		wantWrapped bool
	}{
		{0, 3, 1, false},  // first change starts at the top
		{1, 3, 1, true},   // 2 needs 4, 3 allows 2: round to 1
		{1, 4, 2, false},  // enough for 2
		{1, 1, 3, false},  // 2 skipped, 3 fits
		{3, 5, 1, true},   // past the end
		{99, 5, 1, false}, // removed entry starts at the top
	}
	for _, tc := range tests {
		got, wrapped, ok := nextMap(entries, tc.current, tc.players)
		if !ok || got.ID != tc.want || wrapped != tc.wantWrapped {
			t.Errorf("nextMap(current %d, %d players) = %d, wrapped %v; want %d, wrapped %v", tc.current, tc.players, got.ID, wrapped, tc.want, tc.wantWrapped)
		}
	}

	// nothing fits: just the next one
	strict := []MaplistEntry{{ID: 1, MinPlayers: 10}, {ID: 2, MinPlayers: 10}}
	if got, wrapped, _ := nextMap(strict, 2, 1); got.ID != 1 || !wrapped {
		t.Errorf("nothing fits: got %d, wrapped %v; want 1, true", got.ID, wrapped)
	}
	if _, _, ok := nextMap(nil, 0, 0); ok {
		t.Error("empty list gave a map")
	}
}

func TestMapChangeCommands(t *testing.T) {
	vars := map[string]string{"timelimit": "20", "fraglimit": "50", "dmflags": "1040"}
	var saved [3]sql.NullString

	steps := []struct {
		entry MaplistEntry
		want  []string
	}{
		// overrides save the server's values first
		{MaplistEntry{Name: "q2dm1", Timelimit: 10, Flags: 16}, []string{"set timelimit 10", "set dmflags 16", "gamemap q2dm1"}},
		// still overridden: the saved value stays the server's, not 10
		{MaplistEntry{Name: "q2dm2", Timelimit: 15}, []string{"set timelimit 15", "set dmflags 1040", "gamemap q2dm2"}},
		// nothing overridden: put timelimit back
		{MaplistEntry{Name: "q2dm3"}, []string{"set timelimit 20", "gamemap q2dm3"}},
		{MaplistEntry{Name: "q2dm4"}, []string{"gamemap q2dm4"}},
	}
	for i, step := range steps {
		got := mapChangeCommands(step.entry, &saved, vars)
		if !slices.Equal(got, step.want) {
			t.Errorf("step %d: %q, want %q", i, got, step.want)
		}
		vars["timelimit"] = "999" // serverinfo now shows the override, never saved
	}

	// a cvar missing from serverinfo can't be put back, so isn't saved
	saved = [3]sql.NullString{}
	mapChangeCommands(MaplistEntry{Name: "q2dm1", Fraglimit: 30}, &saved, map[string]string{})
	if saved[1].Valid {
		t.Errorf("saved an unknown fraglimit: %+v", saved[1])
	}
}

func TestAdvanceMaplist(t *testing.T) {
	maplistTestSetup(t)
	owner := "admin@example.com"
	fe := connectedFrontend(t, owner)
	fe.ID = 5
	fe.ServerVars = map[string]string{"timelimit": "20"}
	id, _ := CreateMaplist(owner, "duel")
	AddMaplistEntry(owner, id, MaplistEntry{Name: "q2dm1", Timelimit: 10})
	AddMaplistEntry(owner, id, MaplistEntry{Name: "q2dm2"})

	var logged strings.Builder
	fe.Log = log.New(&logged, "", 0)
	// what was sent, from the log line listing the commands
	sent := func() string {
		t.Helper()
		logged.Reset()
		if err := advanceMaplist(fe); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(logged.String())
	}

	if s := sent(); s != "" {
		t.Fatalf("without a maplist, sent %q", s)
	}
	SetServerMaplist(owner, fe.ID, id)
	if s := sent(); s != "maplist: set timelimit 10; gamemap q2dm1" {
		t.Errorf("first change sent %q", s)
	}
	if s := sent(); s != "maplist: set timelimit 20; gamemap q2dm2" {
		t.Errorf("second change sent %q", s)
	}
	sent()
	if st, _ := serverMaplist(fe.ID); st.Wraps != 1 {
		t.Errorf("after going round: %+v", st)
	}

	// offline: nothing sent and the place doesn't move
	before, _ := serverMaplist(fe.ID)
	fe.Connected = false
	if err := advanceMaplist(fe); err == nil {
		t.Error("no error for an offline server")
	}
	if after, _ := serverMaplist(fe.ID); after.EntryID != before.EntryID {
		t.Errorf("offline server moved from %d to %d", before.EntryID, after.EntryID)
	}
}

func TestLimitHitAdvancesMaplist(t *testing.T) {
	maplistTestSetup(t)
	owner := "admin@example.com"
	fe := connectedFrontend(t, owner)
	fe.ID = 5
	logged := &lockedBuffer{}
	fe.Log = log.New(logged, "", 0)
	id, _ := CreateMaplist(owner, "duel")
	AddMaplistEntry(owner, id, MaplistEntry{Name: "q2dm1"})
	SetServerMaplist(owner, fe.ID, id)
	savedDelay := maplistDelay
	maplistDelay = 0
	t.Cleanup(func() { maplistDelay = savedDelay })

	print := func(text string) {
		fe.Mu.Lock() // as the connection loop holds it
		parse(fe, []byte{CMDPrint, PRINT_HIGH}, []byte(text+"\n\x00"))
		fe.Mu.Unlock()
	}
	print("Timelimit hit.")
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(logged.String(), "maplist: gamemap q2dm1") {
		if time.Now().After(deadline) {
			t.Fatalf("no map change after Timelimit hit., log:\n%s", logged.String())
		}
		time.Sleep(10 * time.Millisecond)
	}

	print("Timelimit was hit.") // anything else doesn't
	time.Sleep(50 * time.Millisecond)
	if n := strings.Count(logged.String(), "maplist: gamemap"); n != 1 {
		t.Errorf("%d map changes, want 1", n)
	}
}
