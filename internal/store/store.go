// Package store is the SQLite ledger and registry.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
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
CREATE TABLE IF NOT EXISTS settings (name TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS keys_ip ON keys(ip, created_at);
CREATE INDEX IF NOT EXISTS keys_label ON keys(label);
CREATE INDEX IF NOT EXISTS usage_ts ON usage(ts);
`

// columns added after the first schema, as (table, column, definition)
var addedColumns = [][3]string{
	{"enrollments", "invite", "TEXT NOT NULL DEFAULT ''"},          // SHA-256 of the invite the enrollment started with
	{"enrollments", "proof", "TEXT NOT NULL DEFAULT ''"},           // owner key id of the taken box whose possession it proved
	{"enrollments", "confirm_hash", "TEXT NOT NULL DEFAULT ''"},    // SHA-256 of the confirmation code redeem returned
	{"enrollments", "confirm_tries", "INTEGER NOT NULL DEFAULT 0"}, // wrong confirmation codes typed at Confirm
	{"keys", "note", "TEXT NOT NULL DEFAULT ''"},                   // the consumer's own label for the key; never shown publicly
	{"boxes", "enrollment", "TEXT NOT NULL DEFAULT ''"},            // hash of the enrollment code whose Confirm the box stands on
}

// Open opens (creating if needed) the database at path and runs migrations.
//
// busy_timeout and foreign_keys are in the DSN, so every pooled connection gets them, and so does
// the admin CLI, a second process on the same file. _txlock=immediate makes a transaction take the
// write lock at BEGIN, where busy_timeout applies, so it waits for the other process instead of
// failing when a read inside it would later upgrade to a write.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	// One connection serialises this process's writes.
	db.SetMaxOpenConns(1)
	for _, q := range []string{"PRAGMA journal_mode=WAL", schema} {
		if _, err := db.Exec(q); err != nil {
			db.Close()
			return nil, err
		}
	}
	for _, c := range addedColumns {
		if err := addColumn(db, c[0], c[1], c[2]); err != nil {
			db.Close()
			return nil, err
		}
	}
	return &Store{db: db}, nil
}

// addColumn adds a column unless the table has it already.
func addColumn(db *sql.DB, table, column, def string) error {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return err
	}
	var have []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		have = append(have, n)
	}
	rows.Close() // before the ALTER: the pool holds one connection
	if err := rows.Err(); err != nil {
		return err
	}
	for _, n := range have {
		if n == column {
			return nil
		}
	}
	_, err = db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + def)
	if err != nil && strings.Contains(err.Error(), "duplicate column name") {
		return nil // the other process added it first
	}
	return err
}

func (s *Store) Close() error { return s.db.Close() }

type Box struct {
	Name, DisplayName, Description, OwnerKeyID, TokenHash, MachineID, CardJSON string
	CreatedAt                                                                  time.Time
	Disabled                                                                   bool
}

// Key is a consumer key. Label is the first 6 characters after ctk_, shown in the public ledger;
// Note is the consumer's own label, never shown publicly.
type Key struct {
	ID, Label, Hash, OwnerBox string
	CreatedAt                 time.Time
	IP                        string
	Disabled                  bool
	Note                      string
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

const insertKeySQL = `INSERT INTO keys(id,label,hash,owner_box,created_at,ip,disabled,note) VALUES(?,?,?,?,?,?,?,?)`

func keyArgs(k Key) []any {
	return []any{k.ID, k.Label, k.Hash, k.OwnerBox, k.CreatedAt.Unix(), k.IP, k.Disabled, k.Note}
}

func (s *Store) InsertKey(k Key) error {
	_, err := s.db.Exec(insertKeySQL, keyArgs(k)...)
	return err
}

func (s *Store) GetKey(id string) (Key, error) {
	var k Key
	var created int64
	err := s.db.QueryRow(`SELECT id,label,hash,owner_box,created_at,ip,disabled,note FROM keys WHERE id=?`, id).
		Scan(&k.ID, &k.Label, &k.Hash, &k.OwnerBox, &created, &k.IP, &k.Disabled, &k.Note)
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
	rows, err := s.db.Query(`SELECT `+usageCols+` FROM usage u WHERE box=? ORDER BY ts, id`, box)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Usage
	for rows.Next() {
		u, err := scanUsage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

const usageCols = `u.id,u.ts,u.box,u.key_id,u.model,u.prompt_tokens,u.completion_tokens,u.ttft_ms,u.duration_ms,u.status,u.test`

// scanUsage reads usageCols, then any extra columns into extra.
func scanUsage(rows *sql.Rows, extra ...any) (Usage, error) {
	var u Usage
	var ts int64
	var p, c, f sql.NullInt64
	dest := append([]any{&u.ID, &ts, &u.Box, &u.KeyID, &u.Model, &p, &c, &f, &u.DurationMS, &u.Status, &u.Test}, extra...)
	if err := rows.Scan(dest...); err != nil {
		return u, err
	}
	u.TS = time.Unix(ts, 0).UTC()
	u.PromptTokens, u.CompletionTokens, u.TTFTMS = intPtr(p), intPtr(c), intPtr(f)
	return u, nil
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

// Errors from the enrollment and admin methods.
var (
	ErrNameTaken  = errors.New("box name is taken")
	ErrInviteUsed = errors.New("invite already used")
	ErrStale      = errors.New("enrollment is not in the state this step needs")
)

// Invite is one producer invite. Code is the SHA-256 of what the admin handed out.
type Invite struct {
	Code, Note string
	UsedAt     *time.Time
}

func (s *Store) InsertInvite(code, note string) error {
	_, err := s.db.Exec(`INSERT INTO invites(code,note) VALUES(?,?)`, code, note)
	return err
}

func (s *Store) GetInvite(code string) (Invite, error) {
	var in Invite
	var used sql.NullInt64
	err := s.db.QueryRow(`SELECT code,note,used_at FROM invites WHERE code=?`, code).Scan(&in.Code, &in.Note, &used)
	if used.Valid {
		t := time.Unix(used.Int64, 0).UTC()
		in.UsedAt = &t
	}
	return in, err
}

// Enrollment is one enrollment code. Code, the secrets, the box token, Invite and ConfirmHash are
// SHA-256 hashes. State is waiting, redeemed, confirmed or expired. Proof is the owner key id of the
// box whose owner key or box token the enrollment presented; empty when it proved nothing.
// ConfirmHash is the hash of the confirmation code redeem returned to the agent; ConfirmTries counts
// the wrong codes typed at Confirm.
type Enrollment struct {
	Code, Box, DisplayName              string
	BrowserSecretHash, RedeemSecretHash string
	MachineJSON, State                  string
	ExpiresAt                           time.Time
	BoxTokenHash, Invite                string
	Proof                               string
	ConfirmHash                         string
	ConfirmTries                        int
}

func (s *Store) InsertEnrollment(e Enrollment) error {
	_, err := s.db.Exec(`INSERT INTO enrollments(code,box,display_name,browser_secret_hash,redeem_secret_hash,
machine_json,state,expires_at,box_token_hash,invite,proof) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, e.Code, e.Box, e.DisplayName,
		e.BrowserSecretHash, e.RedeemSecretHash, e.MachineJSON, e.State, e.ExpiresAt.Unix(), e.BoxTokenHash, e.Invite, e.Proof)
	return err
}

func (s *Store) GetEnrollment(code string) (Enrollment, error) {
	var e Enrollment
	var exp int64
	err := s.db.QueryRow(`SELECT code,box,display_name,browser_secret_hash,redeem_secret_hash,machine_json,state,
expires_at,box_token_hash,invite,proof,confirm_hash,confirm_tries FROM enrollments WHERE code=?`, code).Scan(&e.Code,
		&e.Box, &e.DisplayName, &e.BrowserSecretHash, &e.RedeemSecretHash, &e.MachineJSON, &e.State, &exp, &e.BoxTokenHash,
		&e.Invite, &e.Proof, &e.ConfirmHash, &e.ConfirmTries)
	e.ExpiresAt = time.Unix(exp, 0).UTC()
	return e, err
}

// changed returns ErrStale when an update matched no row.
func changed(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrStale
	}
	return nil
}

// RedeemEnrollment moves a waiting, unexpired enrollment to redeemed with the machine that redeemed
// it, the hash of its confirmation code and the proof of possession it holds by now. ErrStale otherwise.
func (s *Store) RedeemEnrollment(code, redeemSecretHash, confirmHash, machineJSON, proof string, now time.Time) error {
	return changed(s.db.Exec(`UPDATE enrollments SET state='redeemed', redeem_secret_hash=?, confirm_hash=?,
machine_json=?, proof=? WHERE code=? AND state='waiting' AND expires_at>?`, redeemSecretHash, confirmHash, machineJSON,
		proof, code, now.Unix()))
}

// FailConfirm counts one wrong confirmation code against a redeemed enrollment, in one statement,
// and expires the enrollment at the max-th. It reports whether the enrollment is now expired.
// ErrStale when the enrollment is no longer redeemed.
func (s *Store) FailConfirm(code string, max int) (bool, error) {
	var state string
	err := s.db.QueryRow(`UPDATE enrollments SET confirm_tries=confirm_tries+1,
state=CASE WHEN confirm_tries+1>=? THEN 'expired' ELSE state END
WHERE code=? AND state='redeemed' RETURNING state`, max, code).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrStale
	}
	return state == "expired", err
}

// ExpireEnrollment marks a waiting or redeemed enrollment expired once its time has passed.
func (s *Store) ExpireEnrollment(code string, now time.Time) error {
	_, err := s.db.Exec(`UPDATE enrollments SET state='expired' WHERE code=? AND state IN ('waiting','redeemed')
AND expires_at<=?`, code, now.Unix())
	return err
}

// Confirm is what ConfirmEnrollment writes.
type Confirm struct {
	Code       string    // the enrollment code's hash
	MachineID  string    // of the machine that redeemed it; informational
	OwnerKey   Key       // a new owner key, used only when the box needs one
	TokenUntil time.Time // the agent can collect its box token until then
	Now        time.Time
}

// ConfirmEnrollment, in one transaction, uses the enrollment's invite and marks the enrollment
// confirmed. For a free name it creates the box with c.OwnerKey as its owner key. For a taken name
// the enrollment must have proved possession of that same box (its Proof is the box's owner key
// id); the box keeps its created time, usage and owner key unchanged, takes the new card, and its
// token is cleared until the agent collects a new one. Either way the box records the enrollment,
// so only this enrollment's agent collects the next token. An empty display name keeps the box's own,
// or on a new box is the box name. It returns the owner key id and whether c.OwnerKey was issued.
// Errors: ErrStale (not redeemed, or expired), ErrInviteUsed, ErrNameTaken (no proof for this box).
func (s *Store) ConfirmEnrollment(c Confirm) (string, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", false, err
	}
	defer tx.Rollback()
	var box, display, machine, invite, state, proof string
	var exp int64
	err = tx.QueryRow(`SELECT box,display_name,machine_json,invite,state,expires_at,proof FROM enrollments WHERE code=?`,
		c.Code).Scan(&box, &display, &machine, &invite, &state, &exp, &proof)
	if err != nil {
		return "", false, err
	}
	if state != "redeemed" || exp <= c.Now.Unix() {
		return "", false, ErrStale
	}
	if err := changed(tx.Exec(`UPDATE invites SET used_at=? WHERE code=? AND used_at IS NULL`, c.Now.Unix(), invite)); err != nil {
		if errors.Is(err, ErrStale) {
			return "", false, ErrInviteUsed
		}
		return "", false, err
	}
	k := c.OwnerKey
	k.OwnerBox = box
	var ownerID string
	err = tx.QueryRow(`SELECT owner_key_id FROM boxes WHERE name=?`, box).Scan(&ownerID)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err := tx.Exec(insertKeySQL, keyArgs(k)...); err != nil {
			return "", false, err
		}
		if display == "" {
			display = box
		}
		if _, err := tx.Exec(`INSERT INTO boxes(name,display_name,owner_key_id,machine_id,card_json,created_at,enrollment)
VALUES(?,?,?,?,?,?,?)`, box, display, k.ID, c.MachineID, machine, c.Now.Unix(), c.Code); err != nil {
			return "", false, err
		}
		if err := markConfirmed(tx, c); err != nil {
			return "", false, err
		}
		return k.ID, true, tx.Commit()
	}
	if err != nil {
		return "", false, err
	}
	if proof == "" || proof != ownerID {
		return "", false, ErrNameTaken
	}
	issued := false
	var one int
	if err := tx.QueryRow(`SELECT 1 FROM keys WHERE id=?`, ownerID).Scan(&one); errors.Is(err, sql.ErrNoRows) {
		if _, err := tx.Exec(insertKeySQL, keyArgs(k)...); err != nil { // the owner key row is missing: issue one
			return "", false, err
		}
		ownerID, issued = k.ID, true
	} else if err != nil {
		return "", false, err
	}
	if _, err := tx.Exec(`UPDATE boxes SET display_name=CASE WHEN ?='' THEN display_name ELSE ? END, card_json=?,
machine_id=?, owner_key_id=?, token_hash='', enrollment=? WHERE name=?`, display, display, machine, c.MachineID, ownerID,
		c.Code, box); err != nil {
		return "", false, err
	}
	if err := markConfirmed(tx, c); err != nil {
		return "", false, err
	}
	return ownerID, issued, tx.Commit()
}

func markConfirmed(tx *sql.Tx, c Confirm) error {
	return changed(tx.Exec(`UPDATE enrollments SET state='confirmed', expires_at=? WHERE code=? AND state='redeemed'`,
		c.TokenUntil.Unix(), c.Code))
}

// IssueBoxToken stores the hash of the box token for a confirmed enrollment, once, before the
// enrollment's token window ends, and returns the box. The box must still stand on that
// enrollment's Confirm, so an earlier Confirm never replaces the token of the machine serving the
// name now. ErrStale when the token was collected already or the window has passed;
// sql.ErrNoRows when the box was released or enrolled again since.
func (s *Store) IssueBoxToken(code, tokenHash string, now time.Time) (string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var box string
	err = tx.QueryRow(`SELECT box FROM enrollments WHERE code=? AND state='confirmed' AND box_token_hash='' AND expires_at>?`,
		code, now.Unix()).Scan(&box)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrStale
	}
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(`UPDATE enrollments SET box_token_hash=? WHERE code=?`, tokenHash, code); err != nil {
		return "", err
	}
	if err := changed(tx.Exec(`UPDATE boxes SET token_hash=? WHERE name=? AND enrollment=?`, tokenHash, box, code)); err != nil {
		if errors.Is(err, ErrStale) {
			return "", sql.ErrNoRows
		}
		return "", err
	}
	return box, tx.Commit()
}

// InsertKeyLimited inserts the consumer key k unless max consumer keys came from k.IP after since.
// It is one statement, so two requests cannot both pass the count. It reports whether k was inserted.
func (s *Store) InsertKeyLimited(k Key, since time.Time, max int) (bool, error) {
	args := append(keyArgs(k), k.IP, since.Unix(), max)
	res, err := s.db.Exec(`INSERT INTO keys(id,label,hash,owner_box,created_at,ip,disabled,note)
SELECT ?,?,?,?,?,?,?,? WHERE (SELECT COUNT(*) FROM keys WHERE ip=? AND owner_box='' AND created_at>?) < ?`, args...)
	if err := changed(res, err); err != nil {
		if errors.Is(err, ErrStale) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// DisableKey disables the key whose id is ref or, failing that, the one key whose label is ref.
func (s *Store) DisableKey(ref string) (Key, error) {
	k, err := s.GetKey(ref)
	if errors.Is(err, sql.ErrNoRows) {
		var ids []string
		rows, qerr := s.db.Query(`SELECT id FROM keys WHERE label=?`, ref)
		if qerr != nil {
			return Key{}, qerr
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return Key{}, err
			}
			ids = append(ids, id)
		}
		rows.Close()
		switch len(ids) {
		case 0:
			return Key{}, sql.ErrNoRows
		case 1:
			k, err = s.GetKey(ids[0])
		default:
			return Key{}, fmt.Errorf("label %s matches %d keys (%s); give the key id", ref, len(ids), strings.Join(ids, ", "))
		}
	}
	if err != nil {
		return Key{}, err
	}
	if _, err := s.db.Exec(`UPDATE keys SET disabled=1 WHERE id=?`, k.ID); err != nil {
		return Key{}, err
	}
	k.Disabled = true
	return k, nil
}

// DisableBox disables a box: its agent is turned away and its card is hidden. sql.ErrNoRows if unknown.
func (s *Store) DisableBox(name string) error {
	err := changed(s.db.Exec(`UPDATE boxes SET disabled=1 WHERE name=?`, name))
	if errors.Is(err, ErrStale) {
		return sql.ErrNoRows
	}
	return err
}

// ReleaseBox deletes a box and its token so the name can be enrolled again. Its usage rows stay in
// the ledger; its owner key loses owner priority and its connection history goes. Every open
// enrollment for the name expires: waiting, redeemed, and confirmed with its token uncollected.
// sql.ErrNoRows if unknown.
func (s *Store) ReleaseBox(name string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := changed(tx.Exec(`DELETE FROM boxes WHERE name=?`, name)); err != nil {
		if errors.Is(err, ErrStale) {
			return sql.ErrNoRows
		}
		return err
	}
	if _, err := tx.Exec(`UPDATE keys SET owner_box='' WHERE owner_box=?`, name); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM connections WHERE box=?`, name); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE enrollments SET state='expired' WHERE box=? AND (state IN ('waiting','redeemed')
OR (state='confirmed' AND box_token_hash=''))`, name); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SetSetting(name, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings(name,value) VALUES(?,?) ON CONFLICT(name) DO UPDATE SET value=excluded.value`,
		name, value)
	return err
}

// Setting returns a setting's value, "" when it was never set.
func (s *Store) Setting(name string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE name=?`, name).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// ListBoxes returns every box by name.
func (s *Store) ListBoxes() ([]Box, error) {
	rows, err := s.db.Query(`SELECT name,display_name,description,owner_key_id,token_hash,machine_id,card_json,created_at,disabled
FROM boxes ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Box
	for rows.Next() {
		var b Box
		var created int64
		if err := rows.Scan(&b.Name, &b.DisplayName, &b.Description, &b.OwnerKeyID, &b.TokenHash, &b.MachineID,
			&b.CardJSON, &created, &b.Disabled); err != nil {
			return nil, err
		}
		b.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, b)
	}
	return out, rows.Err()
}

// Totals counts a box's served requests (status 2xx) and the tokens its engine reported for them.
type Totals struct {
	Box                            string
	Requests                       int
	PromptTokens, CompletionTokens int64
}

// BoxTotals returns each box's totals since the box was created, so a released name's history
// does not show on the card of the box that takes the name next.
func (s *Store) BoxTotals() (map[string]Totals, error) {
	rows, err := s.db.Query(`SELECT u.box, COUNT(*), COALESCE(SUM(u.prompt_tokens),0), COALESCE(SUM(u.completion_tokens),0)
FROM usage u JOIN boxes b ON b.name=u.box WHERE u.status BETWEEN 200 AND 299 AND u.ts>=b.created_at GROUP BY u.box`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Totals{}
	for rows.Next() {
		var t Totals
		if err := rows.Scan(&t.Box, &t.Requests, &t.PromptTokens, &t.CompletionTokens); err != nil {
			return nil, err
		}
		out[t.Box] = t
	}
	return out, rows.Err()
}

// LedgerTotals returns totals per box name over the whole ledger, most requests first. Test boxes
// are left out unless includeTest.
func (s *Store) LedgerTotals(includeTest bool) ([]Totals, error) {
	rows, err := s.db.Query(`SELECT box, COUNT(*), COALESCE(SUM(prompt_tokens),0), COALESCE(SUM(completion_tokens),0)
FROM usage WHERE status BETWEEN 200 AND 299 AND (test=0 OR ?) GROUP BY box ORDER BY COUNT(*) DESC, box`, includeTest)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Totals
	for rows.Next() {
		var t Totals
		if err := rows.Scan(&t.Box, &t.Requests, &t.PromptTokens, &t.CompletionTokens); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// LedgerRow is a usage row with its key's public label.
type LedgerRow struct {
	Usage
	KeyLabel string
}

// LedgerRows returns the newest limit rows. Test rows are left out unless includeTest.
func (s *Store) LedgerRows(limit int, includeTest bool) ([]LedgerRow, error) {
	rows, err := s.db.Query(`SELECT `+usageCols+`, COALESCE(k.label,'') FROM usage u LEFT JOIN keys k ON k.id=u.key_id
WHERE (u.test=0 OR ?) ORDER BY u.ts DESC, u.rowid DESC LIMIT ?`, includeTest, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LedgerRow
	for rows.Next() {
		var r LedgerRow
		if r.Usage, err = scanUsage(rows, &r.KeyLabel); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ConnStats sums a box's connection history.
type ConnStats struct {
	Online       time.Duration // connected time, an open connection counted to now
	Disconnected *time.Time    // the last disconnect, nil if none
}

// ConnectionStats returns ConnStats for every box with connection rows.
func (s *Store) ConnectionStats(now time.Time) (map[string]ConnStats, error) {
	rows, err := s.db.Query(`SELECT box, SUM(COALESCE(disconnected_at, ?) - connected_at), MAX(disconnected_at)
FROM connections GROUP BY box`, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ConnStats{}
	for rows.Next() {
		var box string
		var secs int64
		var last sql.NullInt64
		if err := rows.Scan(&box, &secs, &last); err != nil {
			return nil, err
		}
		cs := ConnStats{Online: time.Duration(secs) * time.Second}
		if last.Valid {
			t := time.Unix(last.Int64, 0).UTC()
			cs.Disconnected = &t
		}
		out[box] = cs
	}
	return out, rows.Err()
}
