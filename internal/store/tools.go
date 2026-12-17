package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"
)

// ErrNodeTaken reports that an execution node name already exists.
var ErrNodeTaken = errors.New("node name is taken")

// Statuses of a plugin tool call in the ledger.
const (
	ToolOK        = "ok"
	ToolError     = "tool_error"
	ToolNodeError = "node_error"
	ToolTimeout   = "timeout"
	ToolNoNode    = "no_node"
)

// Steps of the permission chain that count a refusal.
const (
	RefusedVouch  = "vouch"
	RefusedRate   = "rate"
	RefusedSchema = "schema"
	RefusedNSFC   = "nsfc"
)

// ExecNode is an execution node that dials the gateway to run approved plugins.
type ExecNode struct {
	Name, TokenHash string
	CreatedAt       time.Time
	Disabled        bool
}

const execNodeCols = `name,token_hash,created_at,disabled`

func scanExecNode(row interface{ Scan(...any) error }) (ExecNode, error) {
	var n ExecNode
	var created int64
	err := row.Scan(&n.Name, &n.TokenHash, &created, &n.Disabled)
	n.CreatedAt = time.Unix(created, 0).UTC()
	return n, err
}

// InsertExecNode stores a node; ErrNodeTaken when the name exists.
func (s *Store) InsertExecNode(ctx context.Context, n ExecNode) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO exec_nodes(`+execNodeCols+`) VALUES(?,?,?,?)
		ON CONFLICT(name) DO NOTHING`, n.Name, n.TokenHash, n.CreatedAt.Unix(), n.Disabled)
	if err != nil {
		return err
	}
	if c, err := res.RowsAffected(); err != nil {
		return err
	} else if c == 0 {
		return ErrNodeTaken
	}
	return nil
}

// GetExecNode returns the node called name, or ErrNoRows.
func (s *Store) GetExecNode(ctx context.Context, name string) (ExecNode, error) {
	return scanExecNode(s.db.QueryRowContext(ctx, `SELECT `+execNodeCols+` FROM exec_nodes WHERE name=?`, name))
}

// ExecNodeByTokenHash returns the node whose token hashes to hash, or ErrNoRows.
func (s *Store) ExecNodeByTokenHash(ctx context.Context, hash string) (ExecNode, error) {
	return scanExecNode(s.db.QueryRowContext(ctx, `SELECT `+execNodeCols+` FROM exec_nodes WHERE token_hash=?`, hash))
}

// SetExecNodeDisabled disables or enables a node; ErrNoRows when it is absent.
func (s *Store) SetExecNodeDisabled(ctx context.Context, name string, disabled bool) error {
	return noRows(s.db.ExecContext(ctx, `UPDATE exec_nodes SET disabled=? WHERE name=?`, disabled, name))
}

// ListExecNodes returns every node by name.
func (s *Store) ListExecNodes(ctx context.Context) ([]ExecNode, error) {
	out := []ExecNode{}
	err := scanRows(ctx, s.db, func(rows *sql.Rows) error {
		n, err := scanExecNode(rows)
		out = append(out, n)
		return err
	}, `SELECT `+execNodeCols+` FROM exec_nodes ORDER BY name`)
	return out, err
}

// noRows turns an update that matched no row into ErrNoRows.
func noRows(res sql.Result, err error) error {
	if errors.Is(changed(res, err), ErrStale) {
		return ErrNoRows
	}
	return changed(res, err)
}

// Plugin is an approved plugin: its manifest and the hash of its module.
type Plugin struct {
	Name, ManifestJSON, SHA256 string
	ApprovedAt                 time.Time
	Disabled                   bool
}

const pluginCols = `name,manifest_json,sha256,approved_at,disabled`

func scanPlugin(row interface{ Scan(...any) error }) (Plugin, error) {
	var p Plugin
	var at int64
	err := row.Scan(&p.Name, &p.ManifestJSON, &p.SHA256, &at, &p.Disabled)
	p.ApprovedAt = time.Unix(at, 0).UTC()
	return p, err
}

// ApprovePlugin inserts a plugin, or replaces the manifest, hash and time of one that exists. Its
// disabled flag stays as it was. With dropBindings it also removes every binding of the plugin, in
// the same transaction, and returns the nodes it was bound to, by name.
func (s *Store) ApprovePlugin(ctx context.Context, p Plugin, dropBindings bool) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	removed := []string{}
	if dropBindings {
		if err := scanRows(ctx, tx, scanString(&removed), `DELETE FROM plugin_nodes WHERE plugin=? RETURNING node`, p.Name); err != nil {
			return nil, err
		}
		slices.Sort(removed)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO plugins(name,manifest_json,sha256,approved_at) VALUES(?,?,?,?)
		ON CONFLICT(name) DO UPDATE SET manifest_json=excluded.manifest_json, sha256=excluded.sha256,
		approved_at=excluded.approved_at`, p.Name, p.ManifestJSON, p.SHA256, p.ApprovedAt.Unix()); err != nil {
		return nil, err
	}
	return removed, tx.Commit()
}

// GetPlugin returns the plugin called name, or ErrNoRows.
func (s *Store) GetPlugin(ctx context.Context, name string) (Plugin, error) {
	return scanPlugin(s.db.QueryRowContext(ctx, `SELECT `+pluginCols+` FROM plugins WHERE name=?`, name))
}

// ListPlugins returns every plugin by name.
func (s *Store) ListPlugins(ctx context.Context) ([]Plugin, error) {
	out := []Plugin{}
	err := scanRows(ctx, s.db, func(rows *sql.Rows) error {
		p, err := scanPlugin(rows)
		out = append(out, p)
		return err
	}, `SELECT `+pluginCols+` FROM plugins ORDER BY name`)
	return out, err
}

// SetPluginDisabled disables or enables a plugin; ErrNoRows when it is absent.
func (s *Store) SetPluginDisabled(ctx context.Context, name string, disabled bool) error {
	return noRows(s.db.ExecContext(ctx, `UPDATE plugins SET disabled=? WHERE name=?`, disabled, name))
}

// BindPlugin lets node run plugin. Binding twice leaves one row.
func (s *Store) BindPlugin(ctx context.Context, plugin, node string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO plugin_nodes(plugin,node) VALUES(?,?)`, plugin, node)
	return err
}

// UnbindPlugin removes a binding; ErrNoRows when it is absent.
func (s *Store) UnbindPlugin(ctx context.Context, plugin, node string) error {
	return noRows(s.db.ExecContext(ctx, `DELETE FROM plugin_nodes WHERE plugin=? AND node=?`, plugin, node))
}

// PluginNodes returns the nodes bound to plugin, by name.
func (s *Store) PluginNodes(ctx context.Context, plugin string) ([]string, error) {
	out := []string{}
	err := scanRows(ctx, s.db, scanString(&out), `SELECT node FROM plugin_nodes WHERE plugin=? ORDER BY node`, plugin)
	return out, err
}

// ToolCall is one ledger row for a plugin tool call: counts and timings, never arguments or results.
type ToolCall struct {
	ID                        string
	TS                        time.Time
	Node, Tool, KeyID, Status string
	DurationMS                int
}

// InsertToolCall writes one ledger row; the database refuses a status outside the five.
func (s *Store) InsertToolCall(ctx context.Context, c ToolCall) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO tool_calls(id,ts,node,tool,key_id,duration_ms,status) VALUES(?,?,?,?,?,?,?)`,
		c.ID, c.TS.Unix(), c.Node, c.Tool, c.KeyID, c.DurationMS, c.Status)
	return err
}

// ToolCallCount is the number of calls with one tool, node and status.
type ToolCallCount struct {
	Tool, Node, Status string
	N                  int
}

// ToolCallCounts groups the calls at or after since by tool, node and status.
func (s *Store) ToolCallCounts(ctx context.Context, since time.Time) ([]ToolCallCount, error) {
	out := []ToolCallCount{}
	err := scanRows(ctx, s.db, func(rows *sql.Rows) error {
		var c ToolCallCount
		err := rows.Scan(&c.Tool, &c.Node, &c.Status, &c.N)
		out = append(out, c)
		return err
	}, `SELECT tool,node,status,COUNT(*) FROM tool_calls WHERE ts>=? GROUP BY tool,node,status ORDER BY tool,node,status`, since.Unix())
	return out, err
}

// CountToolRefusal adds one to the refusals of key at step and records when. An NSFC refusal also
// writes a row to nsfc_refusals, which the cool-down reads (NSFCPauseUntil); rows older than a day
// and an hour before at are dropped, since no pause reads them.
func (s *Store) CountToolRefusal(ctx context.Context, keyID, step string, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO tool_refusals(key_id,step,n,last_at) VALUES(?,?,1,?)
		ON CONFLICT(key_id,step) DO UPDATE SET n=n+1, last_at=MAX(last_at,excluded.last_at)`, keyID, step, at.Unix()); err != nil {
		return err
	}
	if step == RefusedNSFC {
		if _, err := tx.ExecContext(ctx, `INSERT INTO nsfc_refusals(key_id,at) VALUES(?,?)`, keyID, at.Unix()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM nsfc_refusals WHERE at<?`, at.Add(-25*time.Hour).Unix()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// NSFCPauseUntil returns when the cool-down on keyID ends, or the zero time when none runs at now. A
// pause starts at the refusal that is the nth NSFC refusal of the key within window (a refusal and
// the n-1 before it, all at most window old), and lasts for pause. recent is the number of NSFC
// refusals within window before now.
func (s *Store) NSFCPauseUntil(ctx context.Context, keyID string, now time.Time, n int, window, pause time.Duration) (until time.Time, recent int, err error) {
	var start sql.NullInt64
	err = s.db.QueryRowContext(ctx, `SELECT MAX(a.at) FROM nsfc_refusals a WHERE a.key_id=? AND a.at>?
		AND (SELECT COUNT(*) FROM nsfc_refusals b WHERE b.key_id=a.key_id AND b.at<=a.at AND b.at>=a.at-?)>=?`,
		keyID, now.Add(-pause).Unix(), int64(window/time.Second), n).Scan(&start)
	if err != nil {
		return time.Time{}, 0, err
	}
	if err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM nsfc_refusals WHERE key_id=? AND at>=?`,
		keyID, now.Add(-window).Unix()).Scan(&recent); err != nil {
		return time.Time{}, 0, err
	}
	if !start.Valid {
		return time.Time{}, recent, nil
	}
	return time.Unix(start.Int64, 0).UTC().Add(pause), recent, nil
}

// ToolRefusal is the refusal count of one key at one step, with the key's label and every box that
// has vouched for the key.
type ToolRefusal struct {
	KeyID, Label, Step string
	N                  int
	LastAt             time.Time
	Vouchers           []RefusalVoucher
}

// RefusalVoucher is one voucher of a refused key: a box, or the steward, with a vouch row for the
// key. A refusal counts against every box that vouched, so a box stays listed after it revokes.
type RefusalVoucher struct {
	Voucher string
	Revoked bool // the vouch was revoked
	Counts  bool // the vouch stands and its voucher counts now (voucherCounts)
}

// ToolRefusals returns every counted refusal, by key and step, each with every voucher that has a
// vouch row for the key, sorted by voucher.
func (s *Store) ToolRefusals(ctx context.Context) ([]ToolRefusal, error) {
	out := []ToolRefusal{}
	err := scanRows(ctx, s.db, func(rows *sql.Rows) error {
		var r ToolRefusal
		var at int64
		err := rows.Scan(&r.KeyID, &r.Label, &r.Step, &r.N, &at)
		r.LastAt = time.Unix(at, 0).UTC()
		out = append(out, r)
		return err
	}, `SELECT r.key_id, COALESCE(k.label,''), r.step, r.n, r.last_at FROM tool_refusals r
	    LEFT JOIN keys k ON k.id=r.key_id ORDER BY r.key_id, r.step`)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Vouchers, err = s.refusalVouchers(ctx, out[i].KeyID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// refusalVouchers returns every voucher with a vouch row for keyID, revoked ones included.
func (s *Store) refusalVouchers(ctx context.Context, keyID string) ([]RefusalVoucher, error) {
	out := []RefusalVoucher{}
	err := scanRows(ctx, s.db, func(rows *sql.Rows) error {
		var v RefusalVoucher
		err := rows.Scan(&v.Voucher, &v.Revoked, &v.Counts)
		out = append(out, v)
		return err
	}, `SELECT v.voucher, v.revoked_at IS NOT NULL, v.revoked_at IS NULL AND `+voucherCounts+` FROM vouches v
	    WHERE v.subject_type=? AND v.subject_id=? ORDER BY v.voucher`, VoucherSteward, VouchSubjectKey, keyID)
	return out, err
}
