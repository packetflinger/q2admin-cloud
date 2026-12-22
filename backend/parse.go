package backend

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"log"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/packetflinger/libq2/message"
	"github.com/packetflinger/q2admind/crypto"
	"github.com/packetflinger/q2admind/frontend"
)

type greeting struct {
	uuid       string
	version    int
	port       int
	maxPlayers int
	encrypted  bool
	challenge  []byte
}

// Loop through all the data from the frontend and act accordingly
func ParseMessage(fe *frontend.Frontend) {
	if fe == nil {
		return
	}
	msg := &fe.Message
	for {
		if msg.Index >= len(msg.Data) {
			break
		}

		switch b := msg.ReadByte(); b {
		case CMDPing:
			Pong(fe)

		case CMDPrint:
			ParsePrint(fe)

		case CMDMap:
			ParseMap(fe)

		case CMDPlayerList:
			ParsePlayerlist(fe)

		case CMDPlayerUpdate:
			ParsePlayerUpdate(fe)

		case CMDConnect:
			ParseConnect(fe)

		case CMDDisconnect:
			ParseDisconnect(fe)

		case CMDCommand:
			ParseCommand(fe)

		case CMDSignal:
			ParseSignal(fe)

		case CMDKeyAck:
			if !ParseKeyAck(fe) {
				be.Logf(LogLevelNormal, "[%s] key ack without a key rotation, disconnecting\n", fe.Name)
				fe.Log.Println("key ack without a key rotation, disconnecting")
				if fe.Connection != nil {
					(*fe.Connection).Close()
				}
				return
			}

		default:
			// Its data can't be skipped without knowing its layout, and
			// reading it as more commands would only misread them.
			fe.Log.Printf("unknown command %d, ignoring the rest of the frame\n", b)
			return
		}
	}
}

func ParseGreeting(msg *message.Buffer) (greeting, error) {
	if msg == nil {
		return greeting{}, fmt.Errorf("null msg buffer")
	}
	if msg.Length < GreetingLength {
		return greeting{}, fmt.Errorf("short greeting (%d)", msg.Length)
	}
	return greeting{
		uuid:       msg.ReadString(),
		version:    int(msg.ReadLong()),
		port:       int(msg.ReadShort()),
		maxPlayers: int(msg.ReadByte()),
		encrypted:  msg.ReadByte() == 1,
		challenge:  msg.ReadData(crypto.RSAKeyLength),
	}, nil
}

// Parse the client's response to the server's auth challenge and compare the
// results. name is the frontend's, for errors.
func (s *Backend) AuthenticateClient(msg *message.Buffer, name string, challenge []byte) (bool, error) {
	if msg == nil {
		return false, fmt.Errorf("null msg buffer")
	}
	if msg.Length != crypto.RSAKeyLength+3 {
		return false, fmt.Errorf("[%s] invalid frontend auth length (%d)", name, msg.Length)
	}

	cmd := msg.ReadByte()
	if cmd != CMDAuth {
		return false, fmt.Errorf("[%s] not a frontend auth message", name)
	}

	cipher := msg.ReadData(msg.ReadShort())
	if len(cipher) == 0 {
		return false, fmt.Errorf("[%s] invalid cipher length", name)
	}

	digestFromFrontend, err := crypto.PrivateDecrypt(s.privateKey, cipher)
	if err != nil {
		be.Logf(LogLevelNormal, "[%s] private key error: %v", name, err)
	}

	digestFromServer, err := crypto.MessageDigest(challenge)
	if err != nil {
		be.Logf(LogLevelInfo, "[%s] hashing error: %v\n", name, err)
	}

	return bytes.Equal(digestFromFrontend, digestFromServer), nil
}

// A player was fragged.
//
// Only two bytes are sent: the clientID of the victim, and of the attacker.
// The means of death are determined by parsing the obituary print. For self
// and environmental frags, the attacker and victim will be the same.
func ParseFrag(fe *frontend.Frontend) {
	if fe == nil {
		return
	}
	var aName string
	msg := &fe.Message
	v := msg.ReadByte()
	a := msg.ReadByte()

	victim, err := fe.FindPlayer(int(v))
	if err != nil {
		fmt.Println("ParseFrag():", err)
		fe.Log.Println("error in ParseFrag():", err)
		fe.ConsoleBroadcast("error in ParseFrag(): " + err.Error())
		return
	}
	attacker, err := fe.FindPlayer(int(a))
	if err != nil {
		aName = "World/Self"
	} else {
		aName = attacker.Name
	}

	if attacker == victim || attacker == nil {
		victim.Suicides++
		victim.Frags--
	} else {
		attacker.Frags++
	}
	victim.Deaths++
	fe.Log.Println("FRAG", aName, ">", victim.Name)
	if attacker != nil {
		aName = playerLink(fe, attacker, q2Text(attacker.Name, ColorDefault), 0)
	}
	fe.ConsoleBroadcast("FRAG " + aName + " > " + playerLink(fe, victim, q2Text(victim.Name, ColorDefault), 0))
}

// Received a ping from a client, send a pong to show we're alive
func Pong(fe *frontend.Frontend) {
	if fe == nil {
		return
	}
	if be.config.GetVerboseLevel() >= LogLevelDeveloperPlus {
		log.Printf("[%s/PING]\n", fe.Name)
	}
	fe.PingCount++
	(&fe.MessageOut).WriteByte(SCMDPong)

	// once per hour-ish
	if (fe.PingCount & 63) == 0 {
		RotateKeys(fe)
	}
}

// A print was sent by the server.
//
// 1 byte: print level
// string: the actual message
func ParsePrint(fe *frontend.Frontend) {
	if fe == nil {
		return
	}
	msg := &fe.Message
	level := msg.ReadByte()
	text := msg.ReadString()

	// remove the newline; an empty print has none
	stripped := strings.TrimSuffix(text, "\n")

	switch level {
	case PRINT_CHAT:
		fe.Log.Println("CHAT", stripped)
		fe.ConsoleBroadcast(Font([]int{ColorGreen, WeightBold}, linkChatName(fe, stripped, ColorGreen)))
	case PRINT_HIGH:
		fe.Log.Println("PRINT", stripped)
		fe.ConsoleBroadcast(Font([]int{ColorBrightMagenta}, q2Text(stripped, ColorBrightMagenta)))

		// the map ended: move on in the server's maplist, if it has one
		if stripped == "Timelimit hit." || stripped == "Fraglimit hit." {
			go func() {
				time.Sleep(maplistDelay)
				if err := advanceMaplist(fe); err != nil {
					fe.Log.Println("maplist:", err)
				}
			}()
		}
	case PRINT_MEDIUM:
		ParseObituary(fe, stripped)
	}

	// re-stifle if needed
	if level == PRINT_CHAT {
		players, err := fe.GetPlayerFromPrint(stripped)
		if err != nil {
			fe.Log.Println(err)
			return
		}
		for _, p := range players {
			if p.Stifled {
				MutePlayer(fe, p, p.StifleLength)
			}
		}
	}
}

// A player connected to the a frontend.
//
// - look up their PTR record
// - Log the connection
// - Apply any rules that match them
func ParseConnect(fe *frontend.Frontend) {
	if fe == nil {
		return
	}
	p := ParsePlayer(fe)
	if p == nil {
		return
	}

	// DNS resolution can take time (up to seconds) to get a response, so
	// logging a connect should be done concurrently to prevent blocking. Rules
	// can depend on DNS names (*.isp.com) so we need to wait for a PTR before
	// processing rules.
	ip, row := p.IP, p.Database_ID
	go func() {
		resolveHostname(fe, p, ip, row)

		line := func(name string) string { return playerLine("CONNECT:", p.ClientID, name, p.IP) }
		fe.Log.Printf("%s", line(fmt.Sprintf("%-*q", quotedNameWidth, p.Name)))
		fe.ConsoleBroadcast(line(playerLink(fe, p, `"`+q2Text(p.Name, ColorDefault)+`"`, quotedNameWidth)))

		// add a slight delay when processing rules
		time.Sleep(1 * time.Second)

		groupRules, err := fe.FetchGroupRules()
		if err != nil {
			be.Logf(LogLevelNormal, "[%s] error loading group rules: %v\n", fe.Name, err)
		}
		// This runs on its own goroutine, alongside the connection's, which
		// also reads and writes the player and the outgoing queue.
		fe.Mu.Lock()
		defer fe.Mu.Unlock()
		match, rules := CheckRules(p, slices.Concat(fe.Rules, groupRules, be.rules))
		if match {
			p.Rules = rules
			ApplyMatchedRules(p, rules)
		}
	}()
}

// quotedNameWidth fits the longest name Quake 2 allows (15 characters) in
// quotes, so what follows a quoted name lines up.
const quotedNameWidth = 15 + 2

// playerLine is a CONNECT or DISCONNECT line: the event, the client slot,
// name (already quoted and padded to quotedNameWidth) and IP, in columns. The
// slot is padded for up to three digits so the names line up too.
func playerLine(event string, client int, name, ip string) string {
	return fmt.Sprintf("%-20s%-6s%s %s", event, "["+strconv.Itoa(client)+"]", name, ip)
}

// ProxyCheckName is the name q2admin's proxy/bot detection briefly gives a
// connecting player before changing it back. It has to match q2admin's.
const ProxyCheckName = "pwsnskle"

// A player disconnected from a q2 server
func ParseDisconnect(fe *frontend.Frontend) {
	if fe == nil {
		return
	}
	clientnum := int((&fe.Message).ReadByte())

	if clientnum < 0 || clientnum > fe.MaxPlayers {
		fe.Log.Printf("Invalid client ID in player disconnect: %d", clientnum)
		be.Logf(LogLevelInfo, "Invalid client number: %d\n%s\n", clientnum, hex.Dump(fe.Message.Data))
		return
	}

	pl, err := fe.FindPlayer(clientnum)
	if err != nil {
		fe.Log.Println("error in ParseDisconnect():", err)
		if fe.ValidPlayerID(clientnum) {
			fe.Players[clientnum] = frontend.Player{} // signals from before they connected
		}
		return
	}

	line := func(name string) string { return playerLine("DISCONNECT:", pl.ClientID, name, pl.IP) }
	fe.Log.Printf("%s", line(fmt.Sprintf("%-*q", quotedNameWidth, pl.Name)))
	fe.ConsoleBroadcast(line(playerLink(fe, pl, `"`+q2Text(pl.Name, ColorDefault)+`"`, quotedNameWidth)))
	fe.RemovePlayer(clientnum)
}

// Frontend told us what map is currently running. Typically happens when the
// map changes.
func ParseMap(fe *frontend.Frontend) {
	if fe == nil {
		return
	}
	mapname := (&fe.Message).ReadString()
	fe.PreviousMap = fe.CurrentMap
	fe.CurrentMap = mapname
	msg := fmt.Sprintf("%-20s %q (was %q)", "MAP_CHANGE:", fe.CurrentMap, fe.PreviousMap)
	fe.Log.Println(msg)
	fe.ConsoleBroadcast(msg)
}

// An obit for every frag is sent from a client.
//
// Called from ParsePrint()
func ParseObituary(fe *frontend.Frontend, obit string) {
	if fe == nil || obit == "" {
		return
	}
	death, err := fe.CalculateDeath(obit)
	if err != nil {
		return
	}
	if death.Victim == nil {
		return
	}
	// the obituary line, with each player's name shown by name()
	deathLine := func(name func(*frontend.Player) string) string {
		if death.Murderer == nil { // single-sided frag
			return fmt.Sprintf("DEATH: %s[%d] (%s)", name(death.Victim), death.Victim.ClientID, death.MeansToString())
		}
		return fmt.Sprintf("DEATH: %s[%d] -> %s[%d] (%s)", name(death.Murderer), death.Murderer.ClientID,
			name(death.Victim), death.Victim.ClientID, death.MeansToString())
	}
	if death.Murderer == nil {
		cid := death.Victim.ClientID
		fe.Players[cid].Deaths++
		fe.Players[cid].Suicides++
		fe.Players[cid].Frags--
		fe.Players[cid].KDR = fe.CalculateKDR(cid)
	} else {
		if fe.Kills == nil {
			fe.Kills = map[string]int{}
		}
		fe.Kills[death.MeansToString()]++ // saved by the next maintenance run
		cidV := death.Victim.ClientID
		cidM := death.Murderer.ClientID
		fe.Players[cidV].Deaths++
		fe.Players[cidM].Frags++
		fe.Players[cidV].KDR = fe.CalculateKDR(cidV)
		fe.Players[cidM].KDR = fe.CalculateKDR(cidM)
	}
	fe.Log.Printf("%s", deathLine(func(p *frontend.Player) string { return p.Name }))
	fe.ConsoleBroadcast(deathLine(func(p *frontend.Player) string { return playerLink(fe, p, q2Text(p.Name, ColorDefault), 0) }))
}

// Client sent a playerlist message.
// 1 byte is quantity
// then that number of players are sent
func ParsePlayerlist(fe *frontend.Frontend) {
	if fe == nil {
		return
	}
	count := (&fe.Message).ReadByte()
	fe.Log.Println("PLAYERLIST", count)
	for i := 0; i < int(count); i++ {
		if p := ParsePlayer(fe); p != nil {
			go resolveHostname(fe, p, p.IP, p.Database_ID)
		}
	}
}

// lookupAddr finds the names for an address (tests replace it).
var lookupAddr = net.LookupAddr

// resolveHostname looks up the PTR record for ip, the address of player p
// on fe, and saves it as p's hostname, in memory and in their player table
// row. p keeps their IP as the hostname if there is no PTR. The lookup can
// take seconds, so call it on its own goroutine without fe locked; it locks
// fe to set the hostname. row is p's Database_ID when the lookup started:
// if it has changed, p's slot has a different player now and only the row
// is updated.
func resolveHostname(fe *frontend.Frontend, p *frontend.Player, ip string, row int64) {
	if ip == "" {
		return
	}
	names, err := lookupAddr(ip)
	if err != nil && !strings.HasSuffix(err.Error(), "no such host") {
		be.Logf(LogLevelNormal, "error looking up dns for %s: %v\n", ip, err)
	}
	if len(names) == 0 {
		return
	}
	host := strings.TrimSuffix(names[0], ".") // just take the first name
	fe.Mu.Lock()
	if p.Database_ID == row {
		p.Hostname = host
	}
	data := fe.Data
	fe.Mu.Unlock()
	if data == nil || row == 0 {
		return
	}
	if _, err := data.Handle.Exec("UPDATE player SET hostname = ? WHERE id = ?", host, row); err != nil {
		be.Logf(LogLevelNormal, "error saving hostname for %s: %v\n", ip, err)
	}
}

// Parse a player message from a client and build a player struct here. Called
// any time a player msg is sent, usually on join or new map.
func ParsePlayer(fe *frontend.Frontend) *frontend.Player {
	if fe == nil {
		return nil
	}
	msg := &fe.Message
	clientnum := msg.ReadByte()
	ping := uint16(msg.ReadShort()) // q2admin sends 0-65535, ReadShort is signed
	userinfo := msg.ReadString()
	clientVersion := msg.ReadString()

	if int(clientnum) > fe.MaxPlayers {
		fe.Log.Println("WARN: invalid client number:", clientnum)
		return nil
	}

	info := frontend.UserinfoMap(userinfo)
	port, err := strconv.Atoi(info["port"])
	if err != nil {
		port = 0
	}
	fov, err := strconv.Atoi(info["fov"])
	if err != nil {
		fov = 0
	}
	newplayer := frontend.Player{
		ClientID:     int(clientnum),
		Userinfo:     userinfo,
		UserInfoHash: crypto.MD5Hash(userinfo),
		UserinfoMap:  info,
		Name:         info["name"],
		IP:           info["ip"],
		Port:         port,
		FOV:          fov,
		ConnectTime:  time.Now().Unix(),
		Cookie:       info["cl_cookie"],
		Frontend:     fe,
		Version:      clientVersion,
		Ping:         int(ping),
		Hostname:     info["ip"], // PTR resolved later

	}

	fe.Log.Printf("PLAYER %d|%s|%s\n", clientnum, newplayer.UserInfoHash, userinfo)

	// signals can come before the player does (see ParseSignal)
	old := fe.Players[newplayer.ClientID]
	newplayer.Signals, newplayer.SignalScore = old.Signals, old.SignalScore
	fe.Players[newplayer.ClientID] = newplayer
	fe.PlayerCount++

	err = fe.AddPlayer(&fe.Players[newplayer.ClientID])
	if err != nil {
		be.Logln(LogLevelInfo, err)
	}
	return &fe.Players[newplayer.ClientID]
}

// A command was issued from a player on a client
func ParseCommand(fe *frontend.Frontend) {
	if fe == nil {
		return
	}
	cmd := (&fe.Message).ReadByte()
	switch cmd {
	case PCMDTeleport:
		Teleport(fe)

	case PCMDInvite:
		Invite(fe)

	case PCMDWhois:
		// Not supported yet, but its client number and name still have to
		// be read so the rest of the frame parses from the right place.
		msg := &fe.Message
		msg.ReadByte()
		msg.ReadString()
	}
}

// A player changed their userinfo, reparse it and re-apply rules
func ParsePlayerUpdate(fe *frontend.Frontend) {
	if fe == nil {
		return
	}
	msg := &fe.Message
	clientnum := msg.ReadByte()
	ping := uint16(msg.ReadShort()) // q2admin sends 0-65535, ReadShort is signed
	userinfo := msg.ReadString()
	// Always read this, even if it's unused, or the rest of the frame would
	// be parsed from the wrong place.
	clientVersion := msg.ReadString()
	hash := crypto.MD5Hash(userinfo)

	player, err := fe.FindPlayer(int(clientnum))
	if err != nil {
		// sometimes player updates are sent before the actual player join
		// message because the join message is waiting on things like the
		// client version and VPN checks. It's a (usually losing) race
		// condition, just swallow the error.
		return
	}

	player.Ping = int(ping)
	// q2admin learns the version after the join message, so it can arrive here
	if clientVersion != "" {
		player.Version = clientVersion
	}

	// nothing we care about changed
	if hash == player.UserInfoHash {
		return
	}

	info := frontend.UserinfoMap(userinfo)
	if info["name"] == ProxyCheckName {
		// Keep the old name and hash, so the revert that follows matches
		// what we already have, even if q2admin never sends it.
		return
	}
	// The engine only includes the address in the userinfo a player connects
	// with, so keep the one we have if this update leaves it out.
	if info["ip"] == "" && player.UserinfoMap["ip"] != "" {
		info["ip"], info["port"] = player.UserinfoMap["ip"], player.UserinfoMap["port"]
	}
	player.UserinfoMap = info
	player.Name = info["name"]
	player.FOV, _ = strconv.Atoi(info["fov"])
	player.Cookie = info["cl_cookie"]
	player.UserInfoHash = hash
}
