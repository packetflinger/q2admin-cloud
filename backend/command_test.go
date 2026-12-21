package backend

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/packetflinger/q2admind/frontend"

	pb "github.com/packetflinger/q2admind/proto"
)

func TestLowerCommandName(t *testing.T) {
	for in, want := range map[string]string{
		"Say Hi There":     "say Hi There",
		"STATUS":           "status",
		"Sv_MaxClients 16": "sv_maxclients 16",
		"say  Two  Spaces": "say  Two  Spaces",
		"":                 "",
	} {
		if got := LowerCommandName(in); got != want {
			t.Errorf("LowerCommandName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestConsoleCommandLowercasesName(t *testing.T) {
	user := &pb.User{Email: "admin@example.com"}
	fe := connectedFrontend(t, user.Email)
	ours, theirs := net.Pipe() // capture what's sent to the frontend
	t.Cleanup(func() { ours.Close(); theirs.Close() })
	fe.Connection = &ours
	sent := make(chan []byte, 1)
	go func() {
		frame, _ := ReadFrame(theirs)
		sent <- frame
		io.Copy(io.Discard, theirs)
	}()
	saved := be.frontends
	be.frontends = []*frontend.Frontend{fe}
	defer func() { be.frontends = saved }()
	watch := make(chan frontend.ConsoleLine, 4)
	fe.AddTerminal(&watch, 0)
	srv := httptest.NewServer(LoadWebsiteRoutes())
	defer srv.Close()
	client := signedInClient(t, srv, user)

	res, err := client.PostForm(srv.URL+"/sv/fe1-uuid/fe1/console/command", url.Values{"cmd": {"Say Hi There"}})
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d", res.StatusCode)
	}
	if frame := <-sent; !bytes.Contains(frame, []byte("say Hi There\n")) {
		t.Errorf("frontend was sent %q, want the command lowercased and the text untouched", frame)
	}
	if echo := (<-watch).Text; !strings.HasSuffix(echo, "> say Hi There") {
		t.Errorf("console watchers saw %q first, want the command", echo)
	}
	if echo := (<-watch).Text; !strings.Contains(echo, "console: Hi There") {
		t.Errorf("console watchers saw %q second, want the say echo", echo)
	}
}

func TestConsoleCommandEchoesSay(t *testing.T) {
	fe := &frontend.Frontend{}
	watch := make(chan frontend.ConsoleLine, 4)
	fe.AddTerminal(&watch, 0)
	for _, tc := range []struct{ cmd, echo string }{
		{"say hi there", "console: hi there"},
		{`Say "quoted text"`, "console: quoted text"},
		{"say", ""},           // nothing to say
		{"gamemap q2dm1", ""}, // only say echoes
		{"sayteam hi", ""},
	} {
		ConsoleCommand(fe, tc.cmd, "joe")
		got := ""
		select {
		case line := <-watch:
			got = line.Text
		default:
		}
		if (tc.echo == "") != (got == "") || !strings.Contains(got, tc.echo) {
			t.Errorf("ConsoleCommand(%q) echoed %q, want %q", tc.cmd, got, tc.echo)
		}
	}
	if sent := string(fe.MessageOut.Data); !strings.Contains(sent, "say \"quoted text\"\n") {
		t.Errorf("the command sent should keep its quotes, got %q", sent)
	}
}

func TestConsoleSayAll(t *testing.T) {
	for _, tc := range []struct{ cmd, says string }{
		{"sayall Hi There", "Hi There"},
		{`SayAll "quoted text"`, "quoted text"},
		{"sayall", ""},
		{"sayall  ", ""},
		{`sayall ""`, ""},
	} {
		fe := &frontend.Frontend{}
		watch := make(chan frontend.ConsoleLine, 4)
		fe.AddTerminal(&watch, 0)
		ConsoleCommand(fe, tc.cmd, "joe")

		want := &frontend.Frontend{}
		SayEveryone(want, PRINT_CHAT, tc.says) // sends nothing for ""
		if !bytes.Equal(fe.MessageOut.Data, want.MessageOut.Data) {
			t.Errorf("ConsoleCommand(%q) sent %q, want %q", tc.cmd, fe.MessageOut.Data, want.MessageOut.Data)
		}
		shows := "usage: sayall <message to say to everyone>"
		if tc.says != "" {
			shows = Font([]int{ColorGreen, WeightBold}, tc.says) // like chat
		}
		if len(watch) != 1 {
			t.Fatalf("ConsoleCommand(%q) showed %d lines, want 1", tc.cmd, len(watch))
		}
		if got := (<-watch).Text; got != shows {
			t.Errorf("ConsoleCommand(%q) showed %q, want %q", tc.cmd, got, shows)
		}
	}
}

func TestConsoleSayPlayer(t *testing.T) {
	echo := func(text string) string { // green like chat, with the player's name linked
		return Font([]int{ColorGreen, WeightBold}, "(joe > "+osc8("/sv/fe1-uuid/fe1/player/1", "claire")+") "+text)
	}
	for _, tc := range []struct{ cmd, says, shows string }{
		{"sayplayer 1 Hi There", "Hi There", echo("Hi There")}, // like chat
		{`SayPlayer  1  "quoted text"`, "quoted text", echo("quoted text")},
		{"sayplayer 1 2 left", "2 left", echo("2 left")},
		{"sayplayer", "", "usage"},
		{"sayplayer 1", "", "usage"},
		{"sayplayer bob hi", "", "usage"},
		{"sayplayer 0 hi", "", "no player 0"}, // empty slot
		{"sayplayer 9 hi", "", "no player 9"},
		{"sayplayer -1 hi", "", "no player -1"},
	} {
		fe := &frontend.Frontend{UUID: "fe1-uuid", Name: "fe1", Players: []frontend.Player{{}, {ClientID: 1, ConnectTime: 1, Name: "claire"}}}
		watch := make(chan frontend.ConsoleLine, 4)
		fe.AddTerminal(&watch, 0)
		ConsoleCommand(fe, tc.cmd, "joe")

		want := &frontend.Frontend{}
		if tc.says != "" { // "" sends nothing
			SayPlayer(want, &fe.Players[1], PRINT_CHAT, "(private msg) "+tc.says)
		}
		if !bytes.Equal(fe.MessageOut.Data, want.MessageOut.Data) {
			t.Errorf("ConsoleCommand(%q) sent %q, want %q", tc.cmd, fe.MessageOut.Data, want.MessageOut.Data)
		}
		if len(watch) != 1 {
			t.Fatalf("ConsoleCommand(%q) showed %d lines, want 1", tc.cmd, len(watch))
		}
		if shown := (<-watch).Text; !strings.Contains(shown, tc.shows) {
			t.Errorf("ConsoleCommand(%q) showed %q, want %q", tc.cmd, shown, tc.shows)
		}
	}
}

func TestConsoleStatus(t *testing.T) {
	conn, _ := net.Pipe()
	defer conn.Close()
	fe := &frontend.Frontend{IPAddress: "100.64.1.2", Port: 27910, Connection: &conn, CurrentMap: "q2dm1"}
	fe.Players = []frontend.Player{
		{ClientID: 0, ConnectTime: 1, Name: "alpha", IP: "192.0.2.1", Frags: 12, Ping: 38},
		{ClientID: 1}, // empty slot
		{ClientID: 2, ConnectTime: 1, Name: "bravo", IP: "192.0.2.2", Frags: 3, Ping: 312},
	}
	watch := make(chan frontend.ConsoleLine, 4)
	fe.AddTerminal(&watch, 0)
	status := func() string {
		t.Helper()
		ConsoleCommand(fe, "Status", "joe")
		select {
		case line := <-watch:
			return line.Text
		default:
			t.Fatal("status printed nothing")
			return ""
		}
	}

	out := status()
	for _, want := range []string{"q2dm1", "  0    12   38 alpha", "192.0.2.1\n", "  2     3  312 bravo", "192.0.2.2"} {
		if !strings.Contains(out, want) {
			t.Errorf("status is missing %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "\n  ") < 2 { // each player on their own line
		t.Errorf("players should be on separate lines:\n%s", out)
	}
	if len(fe.MessageOut.Data) != 0 {
		t.Errorf("status shouldn't be sent to the server, sent %q", fe.MessageOut.Data)
	}

	fe.Players = nil
	fe.Connection = nil
	if out := status(); !strings.Contains(out, "No UDP clients") || !strings.Contains(out, "not connected") {
		t.Errorf("empty, disconnected status:\n%s", out)
	}
}
