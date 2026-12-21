package database

import (
	"database/sql"
	"fmt"

	// "github.com/packetflinger/q2admind/frontend"
	"github.com/packetflinger/q2admind/util"

	_ "github.com/mattn/go-sqlite3"
)

const (
	schema = `
CREATE TABLE IF NOT EXISTS "player" (
	"id"		INTEGER,
	"server"	TEXT,
	"name"		TEXT,
	"ip"		TEXT,
	"hostname"	TEXT,
	"vpn"		INTEGER,
	"cookie"	TEXT,
	"version"	TEXT,
	"userinfo"	TEXT,
	"ping"		INTEGER DEFAULT 0,
	"time"		INTEGER,
	PRIMARY KEY("id" AUTOINCREMENT)
);`

	//	insertPlayer = `
	// INSERT INTO player (server, name, ip, hostname, vpn, cookie, version, userinfo, time)
	// VALUES (?,?,?,?,?,?,?,?,?)`

	search = `SELECT * FROM player WHERE
	(name LIKE ? OR ip LIKE ? OR hostname LIKE ? OR userinfo LIKE ?)`
)

// A struct for holding all our DB stuff
type Database struct {
	Handle *sql.DB
}

// A slice of these is returned for a search. Each represents a player record.
type SearchResult struct {
	ID       int
	Server   string
	Name     string
	IP       string
	Hostname string
	VPN      bool
	Cookie   string
	Version  string
	Userinfo string
	Time     int64
	Ago      string
}

func (d Database) Begin() (*sql.Tx, error) {
	return d.Handle.Begin()
}

// Open will open the database file and return a struct that holds the handle
// to the db. If no database file exists, a new one will be created.
//
// Called from server.Startup()
func Open(filename string) (Database, error) {
	var database Database
	if filename == "" {
		return database, fmt.Errorf("blank database file string")
	}
	db, err := sql.Open("sqlite3", filename)
	if err != nil {
		return database, fmt.Errorf("error opening database: %v", err)
	}
	if err = db.Ping(); err != nil {
		return database, fmt.Errorf("error pinging database: %v", err)
	}
	row := db.QueryRow("PRAGMA schema_version")
	var version int
	err = row.Scan(&version)
	if err != nil {
		return database, fmt.Errorf("error scanning db schema: %v", err)
	}
	if version == 0 {
		_, err := db.Exec(schema)
		if err != nil {
			return database, fmt.Errorf("error loading db schema: %v", err)
		}
	}
	if _, err := db.Exec(groupSchema); err != nil {
		return database, fmt.Errorf("error creating server group tables: %v", err)
	}
	if _, err := db.Exec(statsSchema); err != nil {
		return database, fmt.Errorf("error creating stats tables: %v", err)
	}
	if _, err := db.Exec(commandSchema); err != nil {
		return database, fmt.Errorf("error creating teleport and invite tables: %v", err)
	}
	if _, err := db.Exec(connectionSchema); err != nil {
		return database, fmt.Errorf("error creating connection history table: %v", err)
	}
	if _, err := db.Exec(signalSchema); err != nil {
		return database, fmt.Errorf("error creating signal history table: %v", err)
	}
	if _, err := db.Exec(maplistSchema); err != nil {
		return database, fmt.Errorf("error creating maplist tables: %v", err)
	}
	if _, err := db.Exec(ignoreSchema); err != nil {
		return database, fmt.Errorf("error creating player ignore table: %v", err)
	}
	for _, c := range columnAdditions {
		if err := addColumnIfMissing(db, c.table, c.column, c.decl); err != nil {
			return database, err
		}
	}
	database.Handle = db
	return database, nil
}

// ignoreSchema holds each user's player ignore list: names (spectator bots,
// say) not counted as players on the servers they own.
const ignoreSchema = `
CREATE TABLE IF NOT EXISTS "player_ignore" (
	"owner"	TEXT NOT NULL,
	"name"	TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS "player_ignore_owner" ON "player_ignore" ("owner");`

// groupSchema holds user-defined groups of servers (a frontend can be in any
// number of groups; names are unique per owner) and the users each frontend's
// owner has delegated it to.
const groupSchema = `
CREATE TABLE IF NOT EXISTS "server_group" (
	"id"	INTEGER PRIMARY KEY AUTOINCREMENT,
	"owner"	TEXT NOT NULL,
	"name"	TEXT NOT NULL,
	UNIQUE("owner", "name")
);
CREATE TABLE IF NOT EXISTS "frontend_delegate" (
	"frontend_id"	INTEGER NOT NULL,
	"email"	TEXT NOT NULL,
	PRIMARY KEY("frontend_id", "email")
);
CREATE TABLE IF NOT EXISTS "server_group_member" (
	"group_id"	INTEGER NOT NULL,
	"frontend_id"	INTEGER NOT NULL,
	PRIMARY KEY("group_id", "frontend_id")
);`

// statsSchema holds the samples the maintenance thread takes for the dashboard
// graphs: connected players per server, and kills per weapon per server since
// the previous sample.
const statsSchema = `
CREATE TABLE IF NOT EXISTS "server_sample" (
	"time"	INTEGER NOT NULL,
	"frontend_id"	INTEGER NOT NULL,
	"players"	INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS "server_sample_time" ON "server_sample" ("time");
CREATE TABLE IF NOT EXISTS "frag_sample" (
	"time"	INTEGER NOT NULL,
	"frontend_id"	INTEGER NOT NULL,
	"weapon"	TEXT NOT NULL,
	"kills"	INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS "frag_sample_time" ON "frag_sample" ("time");
CREATE INDEX IF NOT EXISTS "player_time" ON "player" ("time");`

// commandSchema logs each use of the in-game teleport and invite commands,
// for the server page's stats. name and ip are the player's at the time, and
// args is what they typed after the command: for teleport a destination, or
// nothing to list the servers, and for invite the message. destination is the
// server a teleport sent them to, empty when it didn't send them anywhere.
const commandSchema = `
CREATE TABLE IF NOT EXISTS "teleport" (
	"id"	INTEGER PRIMARY KEY AUTOINCREMENT,
	"time"	INTEGER NOT NULL,
	"frontend_id"	INTEGER NOT NULL,
	"name"	TEXT NOT NULL,
	"ip"	TEXT NOT NULL,
	"args"	TEXT NOT NULL,
	"destination"	TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS "teleport_frontend_time" ON "teleport" ("frontend_id", "time");
CREATE TABLE IF NOT EXISTS "invite" (
	"id"	INTEGER PRIMARY KEY AUTOINCREMENT,
	"time"	INTEGER NOT NULL,
	"frontend_id"	INTEGER NOT NULL,
	"name"	TEXT NOT NULL,
	"ip"	TEXT NOT NULL,
	"args"	TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS "invite_frontend_time" ON "invite" ("frontend_id", "time");`

// connectionSchema logs each frontend's connections to the backend:
// connected is 1 when one became trusted and 0 when it ended, with the reason
// it ended.
const connectionSchema = `
CREATE TABLE IF NOT EXISTS "frontend_connection" (
	"id"	INTEGER PRIMARY KEY AUTOINCREMENT,
	"time"	INTEGER NOT NULL,
	"frontend_id"	INTEGER NOT NULL,
	"connected"	INTEGER NOT NULL,
	"reason"	TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS "frontend_connection_frontend_time" ON "frontend_connection" ("frontend_id", "time");`

// signalSchema logs the signals q2admin raises against players, which add
// up to a score that gets a player removed at the server's threshold. event
// is 0 when a signal was raised (or its points changed), 1 when it cleared,
// and 2 when the player was removed; for a removal, signal_name lists every
// signal that counted. points is what the signal added to the score, score
// the player's total afterwards, and threshold the server's limit then (0 if
// off). name and ip are the player's at the time.
const signalSchema = `
CREATE TABLE IF NOT EXISTS "player_signal" (
	"id"	INTEGER PRIMARY KEY AUTOINCREMENT,
	"time"	INTEGER NOT NULL,
	"frontend_id"	INTEGER NOT NULL,
	"client"	INTEGER NOT NULL,
	"event"	INTEGER NOT NULL,
	"signal"	INTEGER NOT NULL,
	"signal_name"	TEXT NOT NULL,
	"points"	INTEGER NOT NULL,
	"score"	INTEGER NOT NULL,
	"threshold"	INTEGER NOT NULL,
	"name"	TEXT NOT NULL,
	"ip"	TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS "player_signal_frontend_time" ON "player_signal" ("frontend_id", "time");
CREATE INDEX IF NOT EXISTS "player_signal_name" ON "player_signal" ("name");`

// maplistSchema holds users' maplists: the maps a server plays in turn.
// Entries are ordered by position. Each override (flags for dmflags,
// fraglimit, timelimit) and player limit (min_players, max_players) is off
// at 0. frontend_maplist is each server's maplist and its place in it:
// entry_id is the map playing now (0 before the first change) and wraps
// counts how often it went past the end. The saved_ columns hold a cvar's
// value from before the maplist first overrode it, NULL when nothing is
// overridden, so it can be put back. A row is kept with maplist_id 0 after
// a server's maplist is removed, so those saved values aren't lost.
const maplistSchema = `
CREATE TABLE IF NOT EXISTS "maplist" (
	"id"	INTEGER PRIMARY KEY AUTOINCREMENT,
	"uuid"	TEXT NOT NULL UNIQUE,
	"owner"	TEXT NOT NULL,
	"name"	TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS "maplist_owner" ON "maplist" ("owner");
CREATE TABLE IF NOT EXISTS "maplist_entry" (
	"id"	INTEGER PRIMARY KEY AUTOINCREMENT,
	"maplist_id"	INTEGER NOT NULL,
	"position"	INTEGER NOT NULL,
	"name"	TEXT NOT NULL,
	"flags"	INTEGER NOT NULL DEFAULT 0,
	"min_players"	INTEGER NOT NULL DEFAULT 0,
	"max_players"	INTEGER NOT NULL DEFAULT 0,
	"fraglimit"	INTEGER NOT NULL DEFAULT 0,
	"timelimit"	INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS "maplist_entry_list" ON "maplist_entry" ("maplist_id", "position");
CREATE TABLE IF NOT EXISTS "frontend_maplist" (
	"frontend_id"	INTEGER PRIMARY KEY,
	"maplist_id"	INTEGER NOT NULL,
	"entry_id"	INTEGER NOT NULL DEFAULT 0,
	"wraps"	INTEGER NOT NULL DEFAULT 0,
	"saved_dmflags"	TEXT,
	"saved_fraglimit"	TEXT,
	"saved_timelimit"	TEXT
);`

// columnAdditions are small schema changes applied to existing databases when
// they're opened.
var columnAdditions = []struct{ table, column, decl string }{
	{"rule", "description", "TEXT"},
	{"player", "ping", "INTEGER DEFAULT 0"}, // milliseconds when they joined
	{"rule", "vpn", "INTEGER DEFAULT 0"},
	{"config", "auth_file", "TEXT DEFAULT 'config/oauth.pb'"}, // OAuth sign-in providers
	{"config", "api_secret", "TEXT DEFAULT ''"},
	{"user", "name", "TEXT DEFAULT ''"},           // what the user is shown as, set on their profile
	{"rule", "server_group", "INTEGER DEFAULT 0"}, // set for a group's rules, instead of frontend               // signs session cookies; generated on first start
}

// addColumnIfMissing adds column to table, unless the table doesn't exist or
// already has it. The names come from columnAdditions, never from input.
func addColumnIfMissing(db *sql.DB, table, column, decl string) error {
	rows, err := db.Query(fmt.Sprintf("PRAGMA table_info(%q)", table))
	if err != nil {
		return fmt.Errorf("reading %s schema: %v", table, err)
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return fmt.Errorf("reading %s schema: %v", table, err)
		}
		if name == column {
			return nil
		}
		found = true
	}
	if !found { // no such table
		return nil
	}
	if _, err := db.Exec(fmt.Sprintf("ALTER TABLE %q ADD COLUMN %q %s", table, column, decl)); err != nil {
		return fmt.Errorf("adding %s.%s: %v", table, column, err)
	}
	return nil
}

// Search will fetch the rows that match the input pattern.
func (d Database) Search(pattern string) ([]SearchResult, error) {
	var results []SearchResult
	if pattern == "" {
		return results, fmt.Errorf("blank search string")
	}
	if len(pattern) < 3 {
		return nil, fmt.Errorf("error search input needs to be at least 3 characters")
	}
	pattern = "%" + pattern + "%"
	st, err := d.Handle.Prepare(search)
	if err != nil {
		return nil, fmt.Errorf("error preparing statement: %v", err)
	}
	defer st.Close()
	res, err := st.Query(pattern, pattern, pattern, pattern)
	if err != nil {
		return nil, fmt.Errorf("error querying for %q: %v", pattern, err)
	}
	defer res.Close()
	for res.Next() {
		var r SearchResult
		err := res.Scan(&r.ID, &r.Server, &r.Name, &r.IP, &r.Hostname, &r.VPN, &r.Cookie, &r.Version, &r.Userinfo, &r.Time)
		if err != nil {
			return nil, fmt.Errorf("error scanning results: %v", err)
		}
		r.Ago = util.TimeAgo(r.Time)
		results = append(results, r)
	}
	return results, nil
}
