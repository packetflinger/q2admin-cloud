// Website page for a connected player and the actions on them.

package backend

import (
	"database/sql"
	"fmt"
	"log"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/gorilla/mux"

	pb "github.com/packetflinger/q2admind/proto"
)

// PlayerViewHandler shows a connected player and the controls for them.
func PlayerViewHandler(w http.ResponseWriter, r *http.Request) {
	user, err := GetSessionUser(r)
	if err != nil {
		RedirectToSignon(w, r)
		return
	}
	fe := frontendFor(w, r, user, false)
	if fe == nil {
		return
	}
	data := PageResponse{SessionUser: user, Frontend: fe, Notice: notices[r.URL.Query().Get("notice")]}
	data.NavHighlight.Servers = "active"
	if id, err := strconv.Atoi(mux.Vars(r)["ClientNum"]); err == nil {
		fe.Mu.Lock()
		data.Player, _ = fe.FindPlayer(id) // nil renders "not connected"
		var name string
		var row int64
		if data.Player != nil {
			name, row = data.Player.Name, data.Player.Database_ID
		}
		fe.Mu.Unlock()
		if name != "" {
			data.UsualPing = usualPing(fe.Name, name, row)
		}
	}
	data.Head.Title = "Player | CloudAdmin"
	tmpl, err := parsePage("player-view.tmpl")
	if err != nil {
		log.Println(err)
		return
	}
	if err := executeLocked(w, tmpl, "player-view", data, fe); err != nil {
		log.Println(err)
	}
}

// PingHistory is a name's average ping over its recent joins to a server.
type PingHistory struct {
	Ms    int
	Joins int // how many joins the average is over, 0 for none
}

// usualPing averages the pings of the last 20 joins to server by players
// called name, leaving out the join in row exclude (the current one). A ping
// well above the usual can be someone else using the name. Joins from before
// pings were recorded (ping 0) don't count.
func usualPing(server, name string, exclude int64) PingHistory {
	var h PingHistory
	var avg sql.NullFloat64
	err := db.Handle.QueryRow(`SELECT AVG(ping), COUNT(*) FROM (
		SELECT ping FROM player WHERE server = ? AND name = ? AND ping > 0 AND id != ?
		ORDER BY id DESC LIMIT 20)`, server, name, exclude).Scan(&avg, &h.Joins)
	if err != nil {
		log.Println("usual ping:", err)
		return PingHistory{}
	}
	h.Ms = int(avg.Float64 + 0.5)
	return h
}

// PlayerActionHandler messages, kicks, mutes or stifles a connected player.
func PlayerActionHandler(w http.ResponseWriter, r *http.Request) {
	user, err := GetSessionUser(r)
	if err != nil {
		RedirectToSignon(w, r)
		return
	}
	fe := frontendFor(w, r, user, false)
	if fe == nil {
		return
	}
	id, _ := strconv.Atoi(mux.Vars(r)["ClientNum"])
	// newlines would break the in-game text, and it's a short chat line
	msg := strings.Join(strings.Fields(r.PostFormValue("msg")), " ")
	if len(msg) > 150 {
		msg = msg[:150]
	}
	secs, secsErr := strconv.Atoi(r.PostFormValue("seconds"))

	fe.Mu.Lock()
	defer fe.Mu.Unlock()
	back := path.Join("/sv", fe.UUID, fe.Name, "player", strconv.Itoa(id))
	p, err := fe.FindPlayer(id)
	if err != nil || !(fe.Connected && fe.Trusted) {
		http.Redirect(w, r, back+"?notice=noplayer", http.StatusSeeOther)
		return
	}
	notice := ""
	switch r.PostFormValue("action") {
	case "message":
		if msg == "" {
			notice = "badinput"
			break
		}
		SayPrivate(fe, p, msg)
		notice = "sent"
	case "kick":
		KickPlayer(fe, p, msg)
		SendMessages(fe)
		http.Redirect(w, r, path.Join("/sv", fe.UUID, fe.Name)+"?notice=kicked#players", http.StatusSeeOther)
		return
	case "ban":
		rule := &pb.Rule{
			Uuid:        uuid.NewString(),
			Type:        pb.RuleType_BAN,
			Scope:       "local",
			Address:     []string{p.IP + "/32"},
			Description: []string{fmt.Sprintf("%s banned by %s from the website", p.Name, user.GetEmail())},
		}
		if msg != "" {
			rule.Message = []string{msg}
		}
		if net.ParseIP(p.IP).To4() == nil {
			rule.Address = []string{p.IP + "/128"}
		}
		if err := fe.InsertRule(rule); err != nil {
			log.Println(err)
			http.Error(w, "500 - unable to save the ban rule", http.StatusInternalServerError)
			return
		}
		fe.Rules = append(fe.Rules, rule)
		KickPlayer(fe, p, msg)
		SendMessages(fe)
		http.Redirect(w, r, path.Join("/sv", fe.UUID, fe.Name)+"?notice=banned#players", http.StatusSeeOther)
		return
	case "blackhole":
		ip := net.ParseIP(p.IP)
		if ip == nil { // it goes out as a console command
			notice = "badinput"
			break
		}
		ConsoleCommand(fe, "addblackhole "+ip.String(), "")
		notice = "blackholed"
	case "mute":
		if secsErr != nil || secs < 0 || secs > 86400 {
			notice = "badinput"
			break
		}
		MutePlayer(fe, p, secs) // 0 is permanent
		notice = "muted"
	case "stifle":
		if secsErr != nil || secs < 1 || secs > StifleMax {
			notice = "badinput"
			break
		}
		StiflePlayer(fe, p, secs)
		notice = "stifled"
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	SendMessages(fe)
	http.Redirect(w, r, back+"?notice="+notice, http.StatusSeeOther)
}
