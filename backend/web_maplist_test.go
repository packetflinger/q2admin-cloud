package backend

import (
	"io"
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
