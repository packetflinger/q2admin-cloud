// The website server list.

package backend

import (
	"cmp"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gorilla/mux"
	"github.com/packetflinger/q2admind/frontend"

	pb "github.com/packetflinger/q2admind/proto"
)

// ServersHandler is the /my-servers page, the main landing page after
// signing in: the user's servers and their activity.
func ServersHandler(w http.ResponseWriter, r *http.Request) {
	u, err := GetSessionUser(r)
	if err != nil {
		RedirectToSignon(w, r)
		return
	}

	page, err := serversPage(u, r.URL.Query().Get("span"))
	if err != nil {
		log.Println(err)
		fmt.Fprintln(w, "error 500")
		return
	}

	tmpl, e := parsePage("servers.tmpl")

	if e != nil {
		log.Println(e)
	} else {
		err = executeLocked(w, tmpl, "my-servers", page, page.Frontends...)
		if err != nil {
			log.Println(err)
		}
	}
}

func serversPage(user *pb.User, span string) (PageResponse, error) {
	var out PageResponse
	if user == nil {
		return out, fmt.Errorf("null user building servers page")
	}
	out.SessionUser = user
	out.Head.Title = "Servers | CloudAdmin"
	out.Frontends = sortServers(FrontendsByIdentity(user.GetEmail()))
	out.NavHighlight.Servers = "active"
	stats, err := loadStats(out.Frontends, span, true) // one row per player
	out.Stats = stats
	return out, err
}

// sortServers sorts fes the way the servers table starts: most players
// first, offline servers last, and ties by name ignoring case (its script can
// then re-sort by other columns).
func sortServers(fes []*frontend.Frontend) []*frontend.Frontend {
	type key struct {
		players int // -1 if offline
		name    string
	}
	keys := map[*frontend.Frontend]key{}
	for _, fe := range fes {
		fe.Mu.Lock()
		k := key{-1, strings.ToLower(fe.Name)}
		if fe.Connected && fe.Trusted {
			k.players = playersOnline(fe)
		}
		keys[fe] = k
		fe.Mu.Unlock()
	}
	slices.SortStableFunc(fes, func(a, b *frontend.Frontend) int {
		return cmp.Or(cmp.Compare(keys[b].players, keys[a].players), strings.Compare(keys[a].name, keys[b].name))
	})
	return fes
}

// DashboardRedirect sends the old /dashboard, which /my-servers replaced, there.
func DashboardRedirect(w http.ResponseWriter, r *http.Request) {
	u := *r.URL
	u.Path = Routes.Servers
	http.Redirect(w, r, u.RequestURI(), http.StatusMovedPermanently)
}

func WebsiteAPIGetConnectedServers(w http.ResponseWriter, r *http.Request) {
	var activeservers []ActiveServer
	for _, s := range be.Frontends() {
		s.Mu.Lock()
		if s.Connected {
			srv := ActiveServer{UUID: s.UUID, Name: s.Name, Playercount: playersOnline(s)}
			activeservers = append(activeservers, srv)
		}
		s.Mu.Unlock()
	}

	j, e := json.Marshal(activeservers)
	if e != nil {
		fmt.Println(e)
		fmt.Fprintf(w, "{}")
		return
	}

	fmt.Fprintf(w, "%s", string(j))
}

// RecentPlayerLimits are the choices for how many visits /recent-players
// shows, and the default.
var (
	RecentPlayerLimits = []int{10, 20, 50, 100, 200}
	recentPlayerLimit  = 20
)

// RecentPlayerPage is one player's visits to the user's servers, newest first.
type RecentPlayerPage struct {
	Name     string
	Sessions []Session
	Limit    int   // how many visits to show
	Limits   []int // the choices for Limit
	Signals  []SignalEvent
}

// RecentPlayerHandler lists the visits of the player the servers page's recent
// players table links to, across all the user's servers.
func RecentPlayerHandler(w http.ResponseWriter, r *http.Request) {
	user, err := GetSessionUser(r)
	if err != nil {
		RedirectToSignon(w, r)
		return
	}
	limit := recentPlayerLimit
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && slices.Contains(RecentPlayerLimits, n) {
		limit = n
	}
	name := mux.Vars(r)["name"]
	fes := FrontendsByIdentity(user.GetEmail())
	sessions, err := loadSessions(fes, 0, name, limit, false)
	if err != nil {
		log.Println(err)
		http.Error(w, "500 - unable to load the player's visits", http.StatusInternalServerError)
		return
	}
	signals, err := loadSignals(fes, name, signalsShown)
	if err != nil {
		log.Println(err)
		http.Error(w, "500 - unable to load the player's signals", http.StatusInternalServerError)
		return
	}
	data := PageResponse{SessionUser: user, RecentPlayer: &RecentPlayerPage{Name: name, Sessions: sessions, Limit: limit, Limits: RecentPlayerLimits, Signals: signals}}
	data.Head.Title = name + " | CloudAdmin"
	data.NavHighlight.Servers = "active"
	tmpl, err := parsePage("recent-player.tmpl")
	if err != nil {
		log.Println(err)
		return
	}
	if err := tmpl.ExecuteTemplate(w, "recent-player", data); err != nil {
		log.Println(err)
	}
}
