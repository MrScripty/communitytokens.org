// Package store is the SQLite ledger and registry.
package store

import (
	"database/sql"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS invites (
  code TEXT PRIMARY KEY, note TEXT NOT NULL DEFAULT '', used_at INTEGER);
CREATE TABLE IF NOT EXISTS enrollments (
  code TEXT PRIMARY KEY, box TEXT NOT NULL, display_name TEXT NOT NULL DEFAULT '',
  browser_secret_hash TEXT NOT NULL DEFAULT '', redeem_secret_hash TEXT NOT NULL DEFAULT '',
  machine_json TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting','redeemed','confirmed','expired')),
  expires_at INTEGER NOT NULL, box_token_hash TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS boxes (
  name TEXT PRIMARY KEY, display_name TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '',
  owner_key_id TEXT NOT NULL DEFAULT '', token_hash TEXT NOT NULL DEFAULT '',
  machine_id TEXT NOT NULL DEFAULT '', card_json TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL, disabled INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS connections (
  box TEXT NOT NULL, connected_at INTEGER NOT NULL, disconnected_at INTEGER);
CREATE TABLE IF NOT EXISTS keys (
  id TEXT PRIMARY KEY, label TEXT NOT NULL DEFAULT '', hash TEXT NOT NULL,
  owner_box TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL,
  ip TEXT NOT NULL DEFAULT '', disabled INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS usage (
  id TEXT PRIMARY KEY, ts INTEGER NOT NULL, box TEXT NOT NULL, key_id TEXT NOT NULL,
  model TEXT NOT NULL DEFAULT '', prompt_tokens INTEGER, completion_tokens INTEGER, ttft_ms INTEGER,
  duration_ms INTEGER NOT NULL DEFAULT 0, status INTEGER NOT NULL DEFAULT 0,
  test INTEGER NOT NULL DEFAULT 0 CHECK (test IN (0,1)));
CREATE INDEX IF NOT EXISTS usage_box_ts ON usage(box, ts);
CREATE INDEX IF NOT EXISTS keys_hash ON keys(hash);
CREATE INDEX IF NOT EXISTS boxes_token_hash ON boxes(token_hash);
CREATE INDEX IF NOT EXISTS connections_box ON connections(box, connected_at);
`

// Open opens (creating if needed) the database at path and runs migrations.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// One connection keeps per-connection PRAGMAs in force and serialises writes.
	db.SetMaxOpenConns(1)
	for _, q := range []string{"PRAGMA journal_mode=WAL", "PRAGMA foreign_keys=ON", "PRAGMA busy_timeout=5000", schema} {
		if _, err := db.Exec(q); err != nil {
			db.Close()
			return nil, err
		}
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

type Box struct {
	Name, DisplayName, Description, OwnerKeyID, TokenHash, MachineID, CardJSON string
	CreatedAt                                                                  time.Time
	Disabled                                                                   bool
}

type Key struct {
	ID, Label, Hash, OwnerBox string
	CreatedAt                 time.Time
	IP                        string
	Disabled                  bool
}

// Usage is one ledger row. Token counts and TTFTMS are nil when the engine did not report them.
type Usage struct {
	ID               string
	TS               time.Time
	Box, KeyID       string
	Model            string
	PromptTokens     *int
	CompletionTokens *int
	TTFTMS           *int
	DurationMS       int
	Status           int
	Test             bool
}

func (s *Store) InsertBox(b Box) error {
	_, err := s.db.Exec(`INSERT INTO boxes(name,display_name,description,owner_key_id,token_hash,machine_id,card_json,created_at,disabled)
VALUES(?,?,?,?,?,?,?,?,?)`, b.Name, b.DisplayName, b.Description, b.OwnerKeyID, b.TokenHash, b.MachineID,
		b.CardJSON, b.CreatedAt.Unix(), b.Disabled)
	return err
}

func (s *Store) GetBox(name string) (Box, error) {
	var b Box
	var created int64
	err := s.db.QueryRow(`SELECT name,display_name,description,owner_key_id,token_hash,machine_id,card_json,created_at,disabled
FROM boxes WHERE name=?`, name).Scan(&b.Name, &b.DisplayName, &b.Description, &b.OwnerKeyID, &b.TokenHash,
		&b.MachineID, &b.CardJSON, &created, &b.Disabled)
	b.CreatedAt = time.Unix(created, 0).UTC()
	return b, err
}

// BoxByTokenHash returns the box whose agent token hashes to hash, or sql.ErrNoRows.
func (s *Store) BoxByTokenHash(hash string) (Box, error) {
	var name string
	if err := s.db.QueryRow(`SELECT name FROM boxes WHERE token_hash=? AND token_hash<>''`, hash).Scan(&name); err != nil {
		return Box{}, err
	}
	return s.GetBox(name)
}

// SetBoxCard stores the latest card the box's agent sent.
func (s *Store) SetBoxCard(name, cardJSON string) error {
	_, err := s.db.Exec(`UPDATE boxes SET card_json=? WHERE name=?`, cardJSON, name)
	return err
}

// Connection is one period an agent was connected; DisconnectedAt is nil while it lasts.
type Connection struct {
	Box            string
	ConnectedAt    time.Time
	DisconnectedAt *time.Time
}

// OpenConnection records an agent connecting and returns the row id for CloseConnection.
func (s *Store) OpenConnection(box string, at time.Time) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO connections(box,connected_at) VALUES(?,?)`, box, at.Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// CloseConnection records the disconnect time of the row OpenConnection returned.
func (s *Store) CloseConnection(id int64, at time.Time) error {
	_, err := s.db.Exec(`UPDATE connections SET disconnected_at=? WHERE rowid=? AND disconnected_at IS NULL`, at.Unix(), id)
	return err
}

// CloseOpenConnections closes every row still open; the gateway calls it at start, when no agent is connected.
func (s *Store) CloseOpenConnections(at time.Time) error {
	_, err := s.db.Exec(`UPDATE connections SET disconnected_at=? WHERE disconnected_at IS NULL`, at.Unix())
	return err
}

// ListConnections returns a box's connection periods oldest first.
func (s *Store) ListConnections(box string) ([]Connection, error) {
	rows, err := s.db.Query(`SELECT box,connected_at,disconnected_at FROM connections WHERE box=? ORDER BY connected_at, rowid`, box)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Connection
	for rows.Next() {
		var c Connection
		var at int64
		var off sql.NullInt64
		if err := rows.Scan(&c.Box, &at, &off); err != nil {
			return nil, err
		}
		c.ConnectedAt = time.Unix(at, 0).UTC()
		if off.Valid {
			t := time.Unix(off.Int64, 0).UTC()
			c.DisconnectedAt = &t
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) InsertKey(k Key) error {
	_, err := s.db.Exec(`INSERT INTO keys(id,label,hash,owner_box,created_at,ip,disabled) VALUES(?,?,?,?,?,?,?)`,
		k.ID, k.Label, k.Hash, k.OwnerBox, k.CreatedAt.Unix(), k.IP, k.Disabled)
	return err
}

func (s *Store) GetKey(id string) (Key, error) {
	var k Key
	var created int64
	err := s.db.QueryRow(`SELECT id,label,hash,owner_box,created_at,ip,disabled FROM keys WHERE id=?`, id).
		Scan(&k.ID, &k.Label, &k.Hash, &k.OwnerBox, &created, &k.IP, &k.Disabled)
	k.CreatedAt = time.Unix(created, 0).UTC()
	return k, err
}

// KeyByHash returns the key whose secret hashes to hash, or sql.ErrNoRows.
func (s *Store) KeyByHash(hash string) (Key, error) {
	var id string
	if err := s.db.QueryRow(`SELECT id FROM keys WHERE hash=?`, hash).Scan(&id); err != nil {
		return Key{}, err
	}
	return s.GetKey(id)
}

func (s *Store) InsertUsage(u Usage) error {
	_, err := s.db.Exec(`INSERT INTO usage(id,ts,box,key_id,model,prompt_tokens,completion_tokens,ttft_ms,duration_ms,status,test)
VALUES(?,?,?,?,?,?,?,?,?,?,?)`, u.ID, u.TS.Unix(), u.Box, u.KeyID, u.Model, nullInt(u.PromptTokens),
		nullInt(u.CompletionTokens), nullInt(u.TTFTMS), u.DurationMS, u.Status, u.Test)
	return err
}

// ListUsage returns a box's usage rows oldest first.
func (s *Store) ListUsage(box string) ([]Usage, error) {
	rows, err := s.db.Query(`SELECT id,ts,box,key_id,model,prompt_tokens,completion_tokens,ttft_ms,duration_ms,status,test
FROM usage WHERE box=? ORDER BY ts, id`, box)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Usage
	for rows.Next() {
		var u Usage
		var ts int64
		var p, c, f sql.NullInt64
		if err := rows.Scan(&u.ID, &ts, &u.Box, &u.KeyID, &u.Model, &p, &c, &f, &u.DurationMS, &u.Status, &u.Test); err != nil {
			return nil, err
		}
		u.TS = time.Unix(ts, 0).UTC()
		u.PromptTokens, u.CompletionTokens, u.TTFTMS = intPtr(p), intPtr(c), intPtr(f)
		out = append(out, u)
	}
	return out, rows.Err()
}

func nullInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func intPtr(n sql.NullInt64) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int64)
	return &v
}
