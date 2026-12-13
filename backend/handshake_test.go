package backend

import (
	"bytes"
	"crypto/rsa"
	"io"
	"log"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/packetflinger/libq2/message"
	"github.com/packetflinger/q2admind/crypto"
	"github.com/packetflinger/q2admind/frontend"
)

const handshakeUUID = "0f6e1b52-3c4d-4e5f-8a9b-0c1d2e3f4a5b" // greetings need a full-length UUID

func testKey(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	priv, pub, err := crypto.GenerateKeyPair(crypto.RSAKeyLength * 8)
	if err != nil {
		t.Fatal(err)
	}
	key, err := crypto.LoadPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return key, string(pub)
}

// handshakeSetup gives the backend a key pair and one frontend, whose key
// pair it returns, with the frontend's log in a temporary directory.
func handshakeSetup(t *testing.T) (*frontend.Frontend, *rsa.PrivateKey) {
	t.Helper()
	t.Chdir(t.TempDir())
	beKey, _ := testKey(t)
	feKey, fePub := testKey(t)
	savedKey, savedFEs := be.privateKey, be.frontends
	t.Cleanup(func() { be.privateKey, be.frontends = savedKey, savedFEs })
	be.privateKey = beKey
	fe := &frontend.Frontend{Name: "fe1", UUID: handshakeUUID, PublicKeyData: fePub, IPAddress: "127.0.0.1"}
	be.frontends = []*frontend.Frontend{fe}
	return fe, feKey
}

// fakeQ2Admin is q2admin's end of a connection, after the handshake.
type fakeQ2Admin struct {
	reply      []byte        // what the backend sent after checking our answer, nil if it hung up
	sessionKey []byte        // for encrypting what we send, if we got in
	conn       net.Conn      // our end
	done       chan struct{} // closed when HandleConnection returns
}

// hangUp closes our end and waits for HandleConnection to finish.
func (q *fakeQ2Admin) hangUp(t *testing.T) {
	t.Helper()
	q.conn.Close()
	q.wait(t)
}

func (q *fakeQ2Admin) wait(t *testing.T) {
	t.Helper()
	select {
	case <-q.done:
	case <-time.After(10 * time.Second):
		t.Fatal("HandleConnection didn't return")
	}
}

// connectAs runs q2admin's side of the handshake against HandleConnection,
// answering the challenge with key.
func connectAs(t *testing.T, key *rsa.PrivateKey) *fakeQ2Admin {
	t.Helper()
	ours, theirs := net.Pipe()
	q := &fakeQ2Admin{conn: theirs, done: make(chan struct{})}
	go func() { be.HandleConnection(ours); close(q.done) }()
	theirs.SetDeadline(time.Now().Add(5 * time.Second))

	nonce := crypto.RandomBytes(challengeLength)
	challenge, err := crypto.PublicEncrypt(&be.privateKey.PublicKey, nonce)
	if err != nil {
		t.Fatal(err)
	}
	var hello message.Buffer
	hello.WriteLong(ProtocolMagic)
	hello.WriteByte(CMDHello)
	hello.WriteString(handshakeUUID)
	hello.WriteLong(versionRequired)
	hello.WriteShort(27910)
	hello.WriteByte(16)
	hello.WriteByte(1) // encrypted
	hello.WriteData(challenge)
	if _, err := theirs.Write(MakeFrame(hello.Data)); err != nil {
		t.Fatal(err)
	}

	frame, err := ReadFrame(theirs)
	if err != nil {
		t.Fatalf("reading the hello ack: %v", err)
	}
	ack := message.NewBuffer(frame)
	if ack.ReadByte() != SCMDHelloAck {
		t.Fatal("expected a hello ack")
	}
	// the wrong key can't read the backend's challenge, so answers wrongly
	backendChallenge := crypto.RandomBytes(challengeLength)
	if blob, err := crypto.PrivateDecrypt(key, ack.ReadData(ack.ReadShort())); err == nil {
		digest, _ := crypto.MessageDigest(nonce)
		if !bytes.Equal(blob[:len(digest)], digest) {
			t.Fatal("the backend answered our challenge wrongly")
		}
		backendChallenge = blob[len(digest) : len(digest)+challengeLength]
		q.sessionKey = blob[len(digest)+challengeLength:]
	}
	digest, _ := crypto.MessageDigest(backendChallenge)
	answer, err := crypto.PublicEncrypt(&be.privateKey.PublicKey, digest)
	if err != nil {
		t.Fatal(err)
	}
	var auth message.Buffer
	auth.WriteByte(CMDAuth)
	auth.WriteShort(len(answer))
	auth.WriteData(answer)
	if _, err := theirs.Write(MakeFrame(auth.Data)); err != nil {
		t.Fatal(err)
	}
	q.reply, _ = ReadFrame(theirs)
	return q
}

// connectedState is what a second connection mustn't change.
type connectedState struct {
	conn       *net.Conn
	send, recv *crypto.Stream
	challenge  []byte
	port       int
	connected  bool
	trusted    bool
}

func stateOf(fe *frontend.Frontend) connectedState {
	fe.Mu.Lock()
	defer fe.Mu.Unlock()
	return connectedState{fe.Connection, fe.SendStream, fe.RecvStream, fe.Challenge, fe.Port, fe.Connected, fe.Trusted}
}

// A second connection with a connected frontend's UUID is turned away
// without disturbing it: an impostor fails to authenticate, and a server
// with a copy of its config and keys is told why it's refused.
func TestHandshakeLeavesConnectedFrontendAlone(t *testing.T) {
	fe, feKey := handshakeSetup(t)
	real, other := net.Pipe()
	t.Cleanup(func() { real.Close(); other.Close() })
	go io.Copy(io.Discard, other)
	stream, _ := crypto.NewStream(crypto.RandomBytes(crypto.AESKeyLength), crypto.ToFrontend)
	fe.Connection, fe.Connected, fe.Trusted, fe.Encrypted = &real, true, true, true
	fe.SendStream, fe.RecvStream, fe.Challenge, fe.Port = stream, stream, []byte("theirs"), 27911
	fe.Log, fe.Server = log.New(io.Discard, "", 0), &be
	before := stateOf(fe)

	impostor, _ := testKey(t)
	q := connectAs(t, impostor)
	q.hangUp(t)
	if q.reply != nil {
		t.Errorf("an impostor got a reply after failing to authenticate: %q", q.reply)
	}
	if got := stateOf(fe); !equalState(got, before) {
		t.Errorf("an impostor changed the connected frontend: %+v, was %+v", got, before)
	}

	q = connectAs(t, feKey)
	q.hangUp(t)
	if len(q.reply) == 0 || q.reply[0] != SCMDError || !strings.Contains(string(q.reply), "already connected") {
		t.Errorf("a duplicate server got %q, want an error saying it's already connected", q.reply)
	}
	if got := stateOf(fe); !equalState(got, before) {
		t.Errorf("a duplicate server changed the connected frontend: %+v, was %+v", got, before)
	}
}

func equalState(a, b connectedState) bool {
	return a.conn == b.conn && a.send == b.send && a.recv == b.recv && bytes.Equal(a.challenge, b.challenge) &&
		a.port == b.port && a.connected == b.connected && a.trusted == b.trusted
}

// With nothing connected, the frontend's server gets in, and is let go when
// it hangs up.
func TestHandshakeConnects(t *testing.T) {
	fe, feKey := handshakeSetup(t)
	q := connectAs(t, feKey)
	if len(q.reply) == 0 || q.reply[0] != SCMDTrusted {
		t.Fatalf("got %q, want SCMDTrusted", q.reply)
	}
	if st := stateOf(fe); !st.connected || st.port != 27910 || st.send == nil || st.recv == nil {
		t.Errorf("after authenticating: %+v", st)
	}
	q.hangUp(t)
	if st := stateOf(fe); st.connected || st.trusted || st.conn != nil {
		t.Errorf("after hanging up: %+v", st)
	}
}

// A frontend that stops sending, its connection dead without having closed,
// is disconnected once frontendIdleTimeout passes; pings keep it connected.
func TestIdleFrontendDisconnected(t *testing.T) {
	fe, feKey := handshakeSetup(t)
	saved := frontendIdleTimeout
	t.Cleanup(func() { frontendIdleTimeout = saved })
	frontendIdleTimeout = 300 * time.Millisecond

	q := connectAs(t, feKey)
	if len(q.reply) == 0 || q.reply[0] != SCMDTrusted {
		t.Fatalf("got %q, want SCMDTrusted", q.reply)
	}
	send, err := crypto.NewStream(q.sessionKey, crypto.ToBackend)
	if err != nil {
		t.Fatal(err)
	}
	for range 6 { // twice the timeout, pinging three times as often
		time.Sleep(100 * time.Millisecond)
		ping, _ := send.Seal([]byte{CMDPing})
		if _, err := q.conn.Write(MakeFrame(ping)); err != nil {
			t.Fatalf("pinging: %v", err)
		}
		if _, err := ReadFrame(q.conn); err != nil { // the pong
			t.Fatalf("reading the pong: %v", err)
		}
	}
	if !stateOf(fe).connected {
		t.Fatal("disconnected while pinging")
	}

	start := time.Now()
	q.wait(t) // without pinging or hanging up
	if waited := time.Since(start); waited < frontendIdleTimeout {
		t.Errorf("disconnected after %v, before the %v timeout", waited, frontendIdleTimeout)
	}
	if stateOf(fe).connected {
		t.Error("still connected after timing out")
	}
}
