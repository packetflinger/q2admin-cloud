package backend

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gorilla/mux"
	pb "github.com/packetflinger/q2admind/proto"
)

// MaplistsHandler lists the user's maplists (GET), or creates one or imports
// maps into one (POST, action=import).
func MaplistsHandler(w http.ResponseWriter, r *http.Request) {
	user, err := GetSessionUser(r)
	if err != nil {
		RedirectToSignon(w, r)
		return
	}
	data := PageResponse{SessionUser: user, Notice: notices[r.URL.Query().Get("notice")]}
	data.Head.Title = "Maplists | CloudAdmin"
	data.NavHighlight.Maplists = "active"
	if r.Method == http.MethodPost {
		var id, result string
		var err error
		if r.PostFormValue("action") == "import" {
			var n int
			id = r.PostFormValue("maplist")
			n, err = ImportMaps(user.GetEmail(), id, r.PostFormValue("maps"))
			result = fmt.Sprintf("?imported=%d", n)
		} else {
			id, err = CreateMaplist(user.GetEmail(), r.PostFormValue("name"))
			result = "?notice=listcreated"
		}
		if errors.Is(err, errNoMaplist) {
			http.NotFound(w, r)
			return
		}
		if err == nil {
			http.Redirect(w, r, "/maplists/"+id+result, http.StatusSeeOther)
			return
		}
		data.FormError, data.Form = err.Error(), r.PostForm
	}
	if data.Maplists, err = MyMaplists(user.GetEmail()); err != nil {
		log.Println(err)
		http.Error(w, "500 - unable to load maplists", http.StatusInternalServerError)
		return
	}
	renderMaplistPage(w, "maplists.tmpl", "maplists", data)
}

// MaplistViewHandler shows one maplist with its maps. ?edit=<entry id> puts
// that map in the form for editing.
func MaplistViewHandler(w http.ResponseWriter, r *http.Request) {
	user, err := GetSessionUser(r)
	if err != nil {
		RedirectToSignon(w, r)
		return
	}
	q := r.URL.Query()
	notice := notices[q.Get("notice")]
	if n, err := strconv.Atoi(q.Get("imported")); err == nil { // a count only, so nothing user-supplied is shown
		notice = &Notice{"success", fmt.Sprintf("Imported %d map(s) to the end of the list.", n)}
	}
	showMaplist(w, r, user, notice, "", nil, q.Get("edit"))
}

// showMaplist renders the maplist page, with a rejected form's error and
// values when there are some.
func showMaplist(w http.ResponseWriter, r *http.Request, user *pb.User, notice *Notice, formError string, form url.Values, edit string) {
	ml, err := MyMaplist(user.GetEmail(), mux.Vars(r)["maplist"])
	if err != nil {
		http.NotFound(w, r)
		return
	}
	data := PageResponse{SessionUser: user, Maplist: ml, Notice: notice, FormError: formError, Form: form}
	for i, e := range ml.Entries {
		if edit != "" && strconv.FormatInt(e.ID, 10) == edit {
			data.MaplistEdit = &ml.Entries[i]
		}
	}
	data.Head.Title = ml.Name + " | CloudAdmin"
	data.NavHighlight.Maplists = "active"
	renderMaplistPage(w, "maplist-view.tmpl", "maplist", data)
}

// MaplistActionHandler renames or deletes a maplist, or adds, saves, removes
// or moves one of its maps.
func MaplistActionHandler(w http.ResponseWriter, r *http.Request) {
	user, err := GetSessionUser(r)
	if err != nil {
		RedirectToSignon(w, r)
		return
	}
	owner, id := user.GetEmail(), mux.Vars(r)["maplist"]
	entryID, _ := strconv.ParseInt(r.PostFormValue("entry"), 10, 64)
	back := "/maplists/" + id
	action := r.PostFormValue("action")
	switch action {
	case "rename":
		err = RenameMaplist(owner, id, r.PostFormValue("name"))
		back += "?notice=listrenamed"
	case "delete":
		err = DeleteMaplist(owner, id)
		back = "/maplists?notice=listdeleted"
	case "add", "save":
		e, formErr := entryFromForm(r)
		e.ID = entryID
		switch {
		case formErr != nil:
			err = formErr
		case action == "add":
			err = AddMaplistEntry(owner, id, e)
			back += "?notice=mapadded"
		default:
			err = UpdateMaplistEntry(owner, id, e)
			back += "?notice=mapsaved"
		}
	case "remove":
		err = DeleteMaplistEntry(owner, id, entryID)
		back += "?notice=mapremoved"
	case "up", "down":
		delta := -1
		if action == "down" {
			delta = 1
		}
		err = MoveMaplistEntry(owner, id, entryID, delta)
		back += "#maps"
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	switch {
	case errors.Is(err, errNoMaplist):
		http.NotFound(w, r)
	case err != nil && (action == "rename" || action == "add" || action == "save"):
		edit := "" // show the form again with what was typed
		if action == "save" {
			edit = r.PostFormValue("entry")
		}
		showMaplist(w, r, user, nil, err.Error(), r.PostForm, edit)
	case err != nil:
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		http.Redirect(w, r, back, http.StatusSeeOther)
	}
}

// MaplistOrderHandler saves a maplist's order after its maps are dragged
// around. The form lists every entry ID as "entry", in the new order.
func MaplistOrderHandler(w http.ResponseWriter, r *http.Request) {
	user, err := GetSessionUser(r)
	if err != nil {
		http.Error(w, "401 - signed out", http.StatusUnauthorized)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var ids []int64
	for _, v := range r.PostForm["entry"] {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			http.Error(w, "bad entry id", http.StatusBadRequest)
			return
		}
		ids = append(ids, id)
	}
	err = ReorderMaplist(user.GetEmail(), mux.Vars(r)["maplist"], ids)
	if errors.Is(err, errNoMaplist) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// entryFromForm reads a maplist entry from the map form. Blank numbers are 0.
func entryFromForm(r *http.Request) (MaplistEntry, error) {
	e := MaplistEntry{Name: cleanMapName(r.PostFormValue("map"))}
	for field, dst := range map[string]*int{
		"flags": &e.Flags, "min": &e.MinPlayers, "max": &e.MaxPlayers,
		"fraglimit": &e.Fraglimit, "timelimit": &e.Timelimit,
	} {
		v := strings.TrimSpace(r.PostFormValue(field))
		if v == "" {
			continue
		}
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil {
			return e, errors.New("the numbers must be whole numbers")
		}
		*dst = int(n)
	}
	return e, nil
}

func renderMaplistPage(w http.ResponseWriter, file, name string, data PageResponse) {
	tmpl, err := parsePage(file)
	if err != nil {
		log.Println(err)
		return
	}
	if err := executeLocked(w, tmpl, name, data); err != nil {
		log.Println(err)
	}
}
