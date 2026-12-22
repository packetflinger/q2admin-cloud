package backend

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/packetflinger/libq2/message"
	"github.com/packetflinger/q2admind/crypto"
	"github.com/packetflinger/q2admind/frontend"
)

func TestPlayerUpdateIgnoresProxyCheckName(t *testing.T) {
	userinfo := func(name string) string { return `\name\` + name + `\skin\male/grunt\cl_cookie\abc` }
	fe := &frontend.Frontend{MaxPlayers: 1}
	fe.Players = []frontend.Player{{ClientID: 0, ConnectTime: 1, Name: "alpha", UserInfoHash: crypto.MD5Hash(userinfo("alpha"))}}
	update := func(name string) {
		fe.Message = message.NewBuffer(append([]byte{0, 0, 0}, append([]byte(userinfo(name)), 0)...)) // slot, ping
		ParsePlayerUpdate(fe)
	}

	update(ProxyCheckName)
	if got := fe.Players[0].Name; got != "alpha" {
		t.Errorf("after the proxy check rename, name = %q, want alpha", got)
	}
	update("alpha") // the revert, if q2admin sends it
	if got := fe.Players[0].Name; got != "alpha" {
		t.Errorf("after the revert, name = %q, want alpha", got)
	}
	update("bravo") // a real rename still works
	if got := fe.Players[0].Name; got != "bravo" {
		t.Errorf("after a real rename, name = %q, want bravo", got)
	}
}

// Only the userinfo a player connects with has their address, so a later
// update without it mustn't drop it from the userinfo box.
func TestPlayerUpdateKeepsIP(t *testing.T) {
	fe := &frontend.Frontend{MaxPlayers: 1}
	fe.Players = []frontend.Player{{ClientID: 0, ConnectTime: 1, Name: "alpha", IP: "192.0.2.1", Port: 27901,
		UserinfoMap: frontend.UserinfoMap(`\name\alpha\ip\192.0.2.1:27901`)}}
	fe.Message = message.NewBuffer(append([]byte{0, 44, 1}, append([]byte(`\name\bravo\skin\male/grunt`), 0, 0)...)) // slot, ping 300
	ParsePlayerUpdate(fe)
	p := fe.Players[0]
	if p.Name != "bravo" || p.Ping != 300 || p.UserinfoMap["ip"] != "192.0.2.1" || p.UserinfoMap["port"] != "27901" || p.IP != "192.0.2.1" {
		t.Errorf("after an update without ip: name %q, userinfo ip %q port %q, IP %q", p.Name, p.UserinfoMap["ip"], p.UserinfoMap["port"], p.IP)
	}
}

// An empty print used to crash cutting off its newline, and a print without
// one lost its last character.
func TestParsePrintTrimsNewline(t *testing.T) {
	fe := connectedFrontend(t, "admin@example.com")
	print := func(text string) string {
		var m message.Buffer
		m.WriteByte(PRINT_HIGH)
		m.WriteString(text)
		fe.Message = message.NewBuffer(m.Data)
		ParsePrint(fe) // mustn't panic
		ch := make(chan frontend.ConsoleLine, 1)
		lines := fe.AddTerminal(&ch, 0)
		fe.TerminalDisconnected(&ch)
		return lines[len(lines)-1].Text
	}
	print("")
	if got := print("hello\n"); !strings.Contains(got, "hello") || strings.Contains(got, "\n") {
		t.Errorf(`"hello\n" became %q`, got)
	}
	if got := print("no newline"); !strings.Contains(got, "no newline") {
		t.Errorf(`"no newline" became %q, want its last character kept`, got)
	}
}

// Names line up whatever the slot's digits, and IPs after the longest name.
func TestPlayerLineColumns(t *testing.T) {
	lines := []string{
		playerLine("CONNECT:", 0, fmt.Sprintf("%-*q", quotedNameWidth, "z0diac"), "5.27.33.118"),
		playerLine("CONNECT:", 10, fmt.Sprintf("%-*q", quotedNameWidth, "m"), "176.192.172.119"),
		playerLine("DISCONNECT:", 255, fmt.Sprintf("%-*q", quotedNameWidth, "fifteen_chars__"), "192.0.2.1"),
	}
	for _, l := range lines {
		name, ip := strings.Index(l, `"`), strings.LastIndex(l, " ")+1
		if name != 26 || ip != name+18 {
			t.Errorf("name at %d, IP at %d, want 26 and 44: %q", name, ip, l)
		}
	}
	if got := lines[1]; got != `CONNECT:            [10]  "m"               176.192.172.119` {
		t.Errorf("line = %q", got)
	}
}

// A player's hostname is their PTR record, saved to their player table row
// too, for players joining and for the player list sent on reconnecting.
func TestHostnameLookup(t *testing.T) {
	saved := lookupAddr
	var lookups atomic.Int32
	t.Cleanup(func() { lookupAddr = saved })
	lookupAddr = func(ip string) ([]string, error) {
		defer lookups.Add(1)
		if ip == "192.0.2.7" {
			return []string{"host7.example.net."}, nil
		}
		return nil, fmt.Errorf("lookup %s: no such host", ip)
	}
	fe, _ := signalFrontend(t)
	player := func(slot int, ip string) []byte {
		var m message.Buffer
		m.WriteByte(slot)
		m.WriteShort(40) // ping
		m.WriteString(`\name\p` + ip + `\ip\` + ip + `:27901`)
		m.WriteString("q2pro")
		return m.Data
	}
	parse(fe, []byte{CMDConnect}, player(0, "192.0.2.7"))
	parse(fe, []byte{CMDPlayerList, 2}, player(1, "192.0.2.7"), player(2, "192.0.2.8"))

	hostname := func(slot int) (mem, row string) {
		fe.Mu.Lock()
		p := fe.Players[slot]
		fe.Mu.Unlock()
		fe.Data.Handle.QueryRow("SELECT hostname FROM player WHERE id = ?", p.Database_ID).Scan(&row)
		return p.Hostname, row
	}
	for deadline := time.Now().Add(5 * time.Second); lookups.Load() < 3; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d of 3 lookups done", lookups.Load())
		}
	}
	for _, slot := range []int{0, 1} {
		deadline := time.Now().Add(5 * time.Second)
		for {
			mem, row := hostname(slot)
			if mem == "host7.example.net" && row == "host7.example.net" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("slot %d: hostname %q, in its row %q; want host7.example.net", slot, mem, row)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if mem, row := hostname(2); mem != "192.0.2.8" || row != "192.0.2.8" { // no PTR: keeps the IP
		t.Errorf("without a PTR: hostname %q, in its row %q", mem, row)
	}
}
