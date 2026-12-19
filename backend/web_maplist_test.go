package backend

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	pb "github.com/packetflinger/q2admind/proto"
)

func TestMaplistPages(t *testing.T) {
	maplistTestSetup(t)
	savedConfig := be.config
	be.config = &pb.Config{}
	t.Cleanup(func() { be.config = savedConfig })
	user := &pb.User{Email: "admin@example.com"}
	srv := httptest.NewServer(LoadWebsiteRoutes())
	defer srv.Close()
	client := signedInClient(t, srv, user)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	post := func(path string, form url.Values) (*http.Response, string) {
		t.Helper()
		res, err := client.PostForm(srv.URL+path, form)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res, string(body)
	}
	get := func(path string) (int, string) {
		t.Helper()
		res, err := client.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}

	res, _ := post("/maplists", url.Values{"name": {"Weekend <DM>"}})
	loc := res.Header.Get("Location")
	id := strings.TrimSuffix(strings.TrimPrefix(loc, "/maplists/"), "?notice=listcreated")
	if res.StatusCode != http.StatusSeeOther || id == loc {
		t.Fatalf("create: %d to %q", res.StatusCode, loc)
	}
	page := "/maplists/" + id
	action := page + "/action"

	post(action, url.Values{"action": {"add"}, "map": {"q2dm1.bsp"}, "timelimit": {"10"}})
	post(action, url.Values{"action": {"add"}, "map": {"q2dm2"}, "min": {"4"}})
	post(action, url.Values{"action": {"add"}, "map": {"q2dm3"}})
	if got := entryNames(t, user.Email, id); !slices.Equal(got, []string{"q2dm1", "q2dm2", "q2dm3"}) {
		t.Fatalf("maps after adding: %v", got)
	}

	// a bad map is shown back on the page, with what was typed
	res, body := post(action, url.Values{"action": {"add"}, "map": {"q2dm1;quit"}, "fraglimit": {"25"}})
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "Not saved: map names") || !strings.Contains(body, `value="25"`) {
		t.Errorf("bad map: status %d, page without the error or form values", res.StatusCode)
	}

	code, body := get(page)
	if code != http.StatusOK || !strings.Contains(body, "Weekend &lt;DM&gt;") || !strings.Contains(body, "10 min") || !strings.Contains(body, "4 or more") {
		t.Errorf("maplist page: status %d", code)
	}
	if code, body := get("/maplists"); code != http.StatusOK || !strings.Contains(body, "q2dm1, q2dm2, q2dm3") {
		t.Errorf("maplists page: status %d", code)
	}

	ml, _ := MyMaplist(user.Email, id)
	first, second, third := ml.Entries[0].ID, ml.Entries[1].ID, ml.Entries[2].ID
	entry := func(id int64) string { return strconv.FormatInt(id, 10) }

	// editing shows the map in the form, saving changes it
	if _, body := get(page + "?edit=" + entry(second)); !strings.Contains(body, "Edit q2dm2") || !strings.Contains(body, `name="min" min="0" value="4"`) {
		t.Error("edit form not filled in")
	}
	post(action, url.Values{"action": {"save"}, "entry": {entry(second)}, "map": {"q2dm2"}, "max": {"8"}})
	if ml, _ := MyMaplist(user.Email, id); ml.Entries[1].MinPlayers != 0 || ml.Entries[1].MaxPlayers != 8 {
		t.Errorf("after save: %+v", ml.Entries[1])
	}

	// dragging posts the whole order
	res, _ = post(page+"/order", url.Values{"entry": {entry(third), entry(first), entry(second)}})
	if res.StatusCode != http.StatusNoContent {
		t.Errorf("reorder: status %d", res.StatusCode)
	}
	if res, _ := post(page+"/order", url.Values{"entry": {entry(third)}}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("partial order: status %d", res.StatusCode)
	}
	post(action, url.Values{"action": {"up"}, "entry": {entry(first)}})
	post(action, url.Values{"action": {"remove"}, "entry": {entry(second)}})
	if got := entryNames(t, user.Email, id); !slices.Equal(got, []string{"q2dm1", "q2dm3"}) {
		t.Errorf("after reorder, move and remove: %v", got)
	}

	if res, body := post(action, url.Values{"action": {"rename"}, "name": {""}}); res.StatusCode != http.StatusOK || !strings.Contains(body, "Not saved") {
		t.Errorf("blank rename: status %d", res.StatusCode)
	}

	// someone else's maplist is not found, whatever is tried
	theirs, _ := CreateMaplist("other@example.com", "theirs")
	if code, _ := get("/maplists/" + theirs); code != http.StatusNotFound {
		t.Errorf("viewing someone else's maplist: status %d", code)
	}
	for _, form := range []url.Values{
		{"action": {"add"}, "map": {"q2dm8"}},
		{"action": {"rename"}, "name": {"mine"}},
		{"action": {"delete"}},
	} {
		if res, _ := post("/maplists/"+theirs+"/action", form); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s on someone else's maplist: status %d", form.Get("action"), res.StatusCode)
		}
	}
	if res, _ := post("/maplists/"+theirs+"/order", url.Values{}); res.StatusCode != http.StatusNotFound {
		t.Errorf("reordering someone else's maplist: status %d", res.StatusCode)
	}
	if _, err := MyMaplist("other@example.com", theirs); err != nil {
		t.Errorf("their maplist was changed: %v", err)
	}

	if res, _ := post(action, url.Values{"action": {"delete"}}); res.Header.Get("Location") != "/maplists?notice=listdeleted" {
		t.Errorf("delete redirected to %q", res.Header.Get("Location"))
	}
	if code, _ := get(page); code != http.StatusNotFound {
		t.Errorf("deleted maplist: status %d", code)
	}
}

func TestServerMaplistSetting(t *testing.T) {
	user := &pb.User{Email: "admin@example.com"}
	up, _, theirs := statsTestSetup(t) // the server page loads stats
	srv := httptest.NewServer(LoadWebsiteRoutes())
	defer srv.Close()
	client := signedInClient(t, srv, user)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	post := func(path string, form url.Values) *http.Response {
		t.Helper()
		res, err := client.PostForm(srv.URL+path, form)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}

	id, _ := CreateMaplist(user.Email, "Weekend DM")
	AddMaplistEntry(user.Email, id, MaplistEntry{Name: "q2dm1"})
	res := post("/sv/fe1-uuid/fe1/maplist", url.Values{"maplist": {id}})
	if res.Header.Get("Location") != "/sv/fe1-uuid/fe1?notice=listset#settings" {
		t.Errorf("set redirected to %q", res.Header.Get("Location"))
	}
	ml, _ := MyMaplist(user.Email, id)
	if st, _ := serverMaplist(up.ID); st.MaplistID != ml.ID {
		t.Errorf("server maplist = %+v, want list %d", st, ml.ID)
	}

	res, err := client.Get(srv.URL + "/sv/fe1-uuid/fe1")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(body), `selected>Weekend DM (1 map)</option>`) || !strings.Contains(string(body), "Starts from the top") {
		t.Errorf("settings tab doesn't show the server's maplist: status %d", res.StatusCode)
	}

	theirList, _ := CreateMaplist("other@example.com", "theirs")
	if res := post("/sv/fe1-uuid/fe1/maplist", url.Values{"maplist": {theirList}}); res.StatusCode != http.StatusNotFound {
		t.Errorf("using someone else's maplist: status %d", res.StatusCode)
	}
	if res := post("/sv/"+theirs.UUID+"/theirs/maplist", url.Values{"maplist": {id}}); res.StatusCode != http.StatusNotFound {
		t.Errorf("setting someone else's server: status %d", res.StatusCode)
	}

	post("/sv/fe1-uuid/fe1/maplist", url.Values{"maplist": {""}})
	if st, _ := serverMaplist(up.ID); st.MaplistID != 0 {
		t.Errorf("maplist not removed: %+v", st)
	}
}

func TestImportMaps(t *testing.T) {
	user := &pb.User{Email: "admin@example.com"}
	groupTestSetup(t, user.Email)
	srv := httptest.NewServer(LoadWebsiteRoutes())
	defer srv.Close()
	client := signedInClient(t, srv, user)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	id, _ := CreateMaplist(user.Email, "duel")
	theirs, _ := CreateMaplist("other@example.com", "theirs")
	AddMaplistEntry(user.Email, id, MaplistEntry{Name: "q2dm8"})
	want := []string{"q2dm8"}

	for _, tc := range []struct {
		list, maps string
		status     int
		shows      string   // on the page
		added      []string // to id
	}{
		{id, "q2dm1, q2dm2.bsp\r\nq2dm3,\r\n\r\n q2dm1 \n", http.StatusSeeOther, "", []string{"q2dm1", "q2dm2", "q2dm3", "q2dm1"}},
		{id, "q2dm4\nq2dm5;quit", http.StatusOK, "q2dm5;quit", nil}, // all or nothing
		{id, " ,\n", http.StatusOK, "enter at least one map name", nil},
		{theirs, "q2dm1", http.StatusNotFound, "", nil},
	} {
		res, err := client.PostForm(srv.URL+"/maplists", url.Values{"action": {"import"}, "maplist": {tc.list}, "maps": {tc.maps}})
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != tc.status || !strings.Contains(string(body), tc.shows) {
			t.Errorf("import %q: status %d, want %d showing %q", tc.maps, res.StatusCode, tc.status, tc.shows)
		}
		if tc.status == http.StatusSeeOther && res.Header.Get("Location") != "/maplists/"+id+"?imported=4" {
			t.Errorf("import redirected to %q", res.Header.Get("Location"))
		}
		want = append(want, tc.added...)
		if got := entryNames(t, user.Email, id); !slices.Equal(got, want) {
			t.Errorf("after importing %q: %v, want %v", tc.maps, got, want)
		}
	}
	if got := entryNames(t, "other@example.com", theirs); len(got) != 0 {
		t.Errorf("imported into someone else's maplist: %v", got)
	}
}

func TestServerMaplistTab(t *testing.T) {
	user := &pb.User{Email: "admin@example.com"}
	up, _, theirs := statsTestSetup(t)
	up.Log = log.New(io.Discard, "", 0)
	srv := httptest.NewServer(LoadWebsiteRoutes())
	defer srv.Close()
	client := signedInClient(t, srv, user)
	page := func(path string) string {
		t.Helper()
		res, err := client.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d", path, res.StatusCode)
		}
		return string(body)
	}
	// just the tab's content: other tabs mark things as current or playing too
	pane := func() string {
		t.Helper()
		_, rest, _ := strings.Cut(page("/sv/fe1-uuid/fe1"), `id="maps"`)
		maps, _, found := strings.Cut(rest, `id="stats"`)
		if !found {
			t.Fatal("no maplist tab content")
		}
		return maps
	}
	const tab, marked = `data-bs-target="#maps"`, `aria-current="true"`

	if strings.Contains(page("/sv/fe1-uuid/fe1"), tab) {
		t.Error("maplist tab shown without a maplist")
	}

	id, _ := CreateMaplist(user.Email, "duel")
	for _, m := range []string{"q2dm1", "q2dm2", "q2dm1"} { // repeats are told apart
		AddMaplistEntry(user.Email, id, MaplistEntry{Name: m})
	}
	SetServerMaplist(user.Email, up.ID, id)
	if !strings.Contains(page("/sv/fe1-uuid/fe1"), tab) {
		t.Error("no maplist tab with a maplist")
	}
	body := pane()
	if !strings.Contains(body, "No map from this list") || strings.Contains(body, marked) {
		t.Error("before the first map change: want the tab with nothing highlighted")
	}

	if err := advanceMaplist(up); err != nil {
		t.Fatal(err)
	}
	up.CurrentMap = "q2dm1"
	body = pane()
	if strings.Count(body, marked) != 1 || !strings.Contains(body, ">playing</span>") {
		t.Error("the current map isn't the one row highlighted as playing")
	}
	up.CurrentMap = "q2dm8" // changed by hand
	if body = pane(); !strings.Contains(body, ">last played</span>") || strings.Contains(body, ">playing</span>") {
		t.Error("a map that isn't running is shown as playing")
	}

	SetServerMaplist(user.Email, up.ID, "")
	if strings.Contains(page("/sv/fe1-uuid/fe1"), tab) {
		t.Error("maplist tab still shown after removing the maplist")
	}

	// a delegate sees the owner's maplist but gets no edit link
	theirList, _ := CreateMaplist(theirs.Owner, "theirs")
	SetServerMaplist(theirs.Owner, theirs.ID, theirList)
	theirs.Delegates = []string{user.Email}
	if body = page("/sv/theirs-uuid/theirs"); !strings.Contains(body, tab) || strings.Contains(body, "Edit maplist") {
		t.Error("delegate: want the tab without an edit link")
	}
}

func TestMaplistsShowTenNames(t *testing.T) {
	var ten, eleven []MaplistEntry
	for i := range 11 {
		e := MaplistEntry{Name: "map" + strconv.Itoa(i+1)}
		if i < 10 {
			ten = append(ten, e)
		}
		eleven = append(eleven, e)
	}
	names := "map1, map2, map3, map4, map5, map6, map7, map8, map9, map10"
	for _, tc := range []struct {
		entries []MaplistEntry
		want    string
	}{{ten, names + "</td>"}, {eleven, names + "...</td>"}} {
		page := renderPage(t, "maplists.tmpl", "maplists", PageResponse{Maplists: []*Maplist{{Name: "duel", Entries: tc.entries}}})
		if !strings.Contains(page, tc.want) {
			t.Errorf("%d maps: page doesn't contain %q", len(tc.entries), tc.want)
		}
	}
}
