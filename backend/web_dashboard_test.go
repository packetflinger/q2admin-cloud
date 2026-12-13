package backend

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/packetflinger/q2admind/frontend"

	pb "github.com/packetflinger/q2admind/proto"
)

func TestServersEmptyState(t *testing.T) {
	data := samplePage()
	data.Frontends = nil
	out := renderPage(t, "servers.tmpl", "my-servers", data)
	if !strings.Contains(out, "Add your first server") {
		t.Error("empty servers page should prompt to add a server")
	}
}

func TestServersVersions(t *testing.T) {
	data := samplePage()
	data.Frontends[0].ServerVars["version"] = "r1q2ded b8012"
	data.Frontends[0].ServerVars["q2admin"] = "r1306~c96d8e1"
	data.Frontends[0].ServerVars["gamename"] = "openffa"
	out := renderPage(t, "servers.tmpl", "my-servers", data)
	for _, want := range []string{">Versions<", "r1q2ded b8012", "r1306~c96d8e1", "openffa"} {
		if !strings.Contains(out, want) {
			t.Errorf("servers page is missing %q", want)
		}
	}

	// a numeric revision replaces the build date
	data.Frontends[0].ServerVars["gamename"] = "opentdm"
	data.Frontends[0].ServerVars["gamedate"] = "Nov 20 2023"
	data.Frontends[0].ServerVars["revision"] = "158"
	out = renderPage(t, "servers.tmpl", "my-servers", data)
	if !strings.Contains(out, "(r158)") || strings.Contains(out, "Nov 20 2023") {
		t.Error("servers page should show OpenTDM's revision instead of the date")
	}

	// offline servers are left out, and with none online so is the table
	offline := &frontend.Frontend{Name: "down", UUID: "dead", ServerVars: map[string]string{"version": "q2proded old"}}
	data.Frontends = append(data.Frontends, offline)
	out = renderPage(t, "servers.tmpl", "my-servers", data)
	if strings.Contains(out, "q2proded old") {
		t.Error("versions table lists an offline server")
	}
	data.Frontends = []*frontend.Frontend{offline}
	out = renderPage(t, "servers.tmpl", "my-servers", data)
	if strings.Contains(out, ">Versions<") {
		t.Error("versions table shown with no servers online")
	}
}

// /dashboard became /my-servers, so old links and bookmarks go there.
func TestDashboardRedirectsToServers(t *testing.T) {
	statsTestSetup(t)
	srv := httptest.NewServer(LoadWebsiteRoutes())
	defer srv.Close()
	client := signedInClient(t, srv, &pb.User{Email: "admin@example.com"})
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Get(srv.URL + "/dashboard?span=7d")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if loc := res.Header.Get("Location"); res.StatusCode != http.StatusMovedPermanently || loc != "/my-servers?span=7d" {
		t.Errorf("/dashboard: status %d to %q, want 301 to /my-servers?span=7d", res.StatusCode, loc)
	}

	client.CheckRedirect = nil
	res, err = client.Get(srv.URL + "/my-servers")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if out := string(body); res.StatusCode != http.StatusOK || !strings.Contains(out, "<h1>Servers</h1>") || !strings.Contains(out, `id="stats"`) {
		t.Errorf("/my-servers: status %d, want the servers table and stats", res.StatusCode)
	}
}

// The servers table starts with the busiest servers, and marks its columns for q2a.js
// to sort by.
func TestServersTableSortable(t *testing.T) {
	up := func(name string, players int) *frontend.Frontend {
		fe := &frontend.Frontend{Name: name, Connected: true, Trusted: true, Players: make([]frontend.Player, 8)}
		for i := range players {
			fe.Players[i].ConnectTime = 1
		}
		return fe
	}
	fes := sortServers([]*frontend.Frontend{{Name: "Alpha"}, up("empty", 0), up("tdm", 3), up("busy", 4), up("Duel", 3)})
	var got []string
	for _, fe := range fes {
		got = append(got, fe.Name)
	}
	if strings.Join(got, ",") != "busy,Duel,tdm,empty,Alpha" {
		t.Errorf("sorted = %v, want most players first, then name, offline last", got)
	}

	data := samplePage()
	data.Frontends = append(data.Frontends, &frontend.Frontend{Name: "down", UUID: "dead"})
	out := renderPage(t, "servers.tmpl", "my-servers", data)
	for _, want := range []string{
		`<table class="table table-hover align-middle" data-q2a-sortable>`,
		`<th data-q2a-sort="text" data-q2a-sort-tiebreak>Server</th>`,
		`<th class="text-end" data-q2a-sort="number" data-q2a-sort-start="reversed" aria-sort="descending">Players</th>`,
		`<td data-q2a-value="down">`,
		`<td class="q2a-mono" data-q2a-value="">`, // offline servers have no map, so sort last
	} {
		if !strings.Contains(out, want) {
			t.Errorf("servers table is missing %q", want)
		}
	}
}
