package backend

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/packetflinger/q2admind/frontend"
	pb "github.com/packetflinger/q2admind/proto"
)

func TestParseIgnoreList(t *testing.T) {
	got, err := parseIgnoreList(" WatchBot, spy\r\n\nwatchbot\n other bot ,")
	if want := []string{"WatchBot", "spy", "other bot"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("parseIgnoreList = %q, %v; want %q", got, err, want)
	}
	if _, err := parseIgnoreList(strings.Repeat("x", maxIgnoredName+1)); err == nil {
		t.Error("a name that's too long was accepted")
	}
	var many []string
	for i := range maxIgnoredPlayers + 1 {
		many = append(many, fmt.Sprint("bot", i))
	}
	if _, err := parseIgnoreList(strings.Join(many, ",")); err == nil {
		t.Error("too many names were accepted")
	}
}

func TestIgnoredPlayersNotCounted(t *testing.T) {
	fe, _, theirs := groupTestSetup(t, "admin@example.com")
	t.Cleanup(func() { ignoredPlayers.names = map[string][]string{} })
	if err := SetIgnoredPlayers("admin@example.com", "watchbot"); err != nil {
		t.Fatal(err)
	}
	if err := loadIgnoredPlayers(); err != nil || !slices.Equal(IgnoredPlayers("admin@example.com"), []string{"watchbot"}) {
		t.Fatalf("after reloading: %q, %v", IgnoredPlayers("admin@example.com"), err)
	}
	fe.Players = []frontend.Player{{ClientID: 0, ConnectTime: 1, Name: "WatchBot"}, {ClientID: 1, ConnectTime: 1, Name: "alpha"}, {}}
	theirs.Players = []frontend.Player{{ClientID: 0, ConnectTime: 1, Name: "WatchBot"}} // another owner's server
	if got := playersOnline(fe); got != 1 {
		t.Errorf("playersOnline = %d, want 1 with the bot left out", got)
	}
	if got := slotsInUse(fe); got != 2 {
		t.Errorf("slotsInUse = %d, want 2", got)
	}
	if got := playersOnline(theirs); got != 1 {
		t.Errorf("another owner's server counted %d players, want 1: the list is only for your servers", got)
	}

	// stats from the player tables
	now := time.Now().Unix()
	if _, err := db.Handle.Exec(`CREATE TABLE IF NOT EXISTS frontend (id INTEGER, name TEXT);
		INSERT INTO frontend VALUES (1, 'fe1'), (3, 'theirs');
		CREATE TABLE IF NOT EXISTS player_stat (player INTEGER, play_time INTEGER, frags INTEGER, deaths INTEGER);
		INSERT INTO player (id, server, name, ip, version, time) VALUES
			(1, 'fe1', 'watchbot', '192.0.2.9', 'bot 1.0', ?1), (2, 'fe1', 'alpha', '192.0.2.1', 'q2pro', ?1), (3, 'theirs', 'WatchBot', '192.0.2.9', 'bot 1.0', ?1);
		INSERT INTO player_stat VALUES (1, 600, 0, 0), (2, 60, 5, 1), (3, 600, 0, 0)`, now); err != nil {
		t.Fatal(err)
	}
	fe.Players = nil // only what's in the database
	theirs.Players = nil
	st, err := loadStats([]*frontend.Frontend{fe, theirs}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if st.UniquePlayers != 2 || st.AvgSession != 330 { // alpha, and the bot on their server
		t.Errorf("unique players %d, average session %d; want 2 and 330", st.UniquePlayers, st.AvgSession)
	}
	var names []string
	for _, s := range st.Recent {
		names = append(names, s.Server+"/"+s.Name)
	}
	if slices.Sort(names); !slices.Equal(names, []string{"fe1/alpha", "theirs/WatchBot"}) {
		t.Errorf("recent players %q", names)
	}
}

func TestProfileIgnoreForm(t *testing.T) {
	user := &pb.User{Email: "admin@example.com"}
	groupTestSetup(t, user.Email)
	t.Cleanup(func() { ignoredPlayers.names = map[string][]string{} })
	srv := httptest.NewServer(LoadWebsiteRoutes())
	defer srv.Close()
	client := signedInClient(t, srv, user)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.PostForm(srv.URL+"/me", url.Values{"ignore": {"watchbot, spy"}})
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if loc := res.Header.Get("Location"); loc != "/me?notice=ignoresaved" {
		t.Errorf("saving the list redirected to %q", loc)
	}
	if got := IgnoredPlayers(user.Email); !slices.Equal(got, []string{"watchbot", "spy"}) {
		t.Errorf("saved %q", got)
	}
	if user.Name != "" {
		t.Errorf("saving the ignore list changed the name to %q", user.Name)
	}
	res, err = client.Get(srv.URL + "/me")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	page, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), ">watchbot\nspy\n</textarea>") {
		t.Error("the profile page doesn't show the saved list")
	}
}
