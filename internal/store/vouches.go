package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Peer vouching subjects and the built-in gateway steward voucher name.
const (
	VouchSubjectBox  = "box"
	VouchSubjectKey  = "key"
	VouchSubjectNode = "node"
	VoucherSteward   = "steward"
)

// ErrAmbiguousKey reports that a short public ledger label matches more than one key.
var ErrAmbiguousKey = errors.New("label matches multiple keys; give the key id")

// ResolveKeyRef looks up a key by its exact id or, failing that, by a unique ledger label.
// Returns sql.ErrNoRows when no key matches, or ErrAmbiguousKey when a label matches multiple keys.
func (s *Store) ResolveKeyRef(ctx context.Context, ref string) (Key, error) {
	k, err := s.GetKey(ctx, ref)
	if !errors.Is(err, sql.ErrNoRows) {
		return k, err
	}
	var ids []string
	if qerr := scanRows(ctx, s.db, scanString(&ids), `SELECT id FROM keys WHERE label=?`, ref); qerr != nil {
		return Key{}, qerr
	}
	switch len(ids) {
	case 0:
		return Key{}, sql.ErrNoRows
	case 1:
		return s.GetKey(ctx, ids[0])
	default:
		return Key{}, ErrAmbiguousKey
	}
}

// AddVouch records or restores an active peer vouch from voucher for (subjectType, subjectID).
// Only opaque box names, key ids, the steward identifier and timestamps are stored.
func (s *Store) AddVouch(ctx context.Context, subjectType, subjectID, voucher string, at time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO vouches(subject_type, subject_id, voucher, vouched_at, revoked_at)
		 VALUES(?, ?, ?, ?, NULL)
		 ON CONFLICT(subject_type, subject_id, voucher)
		 DO UPDATE SET vouched_at=excluded.vouched_at, revoked_at=NULL`,
		subjectType, subjectID, voucher, at.Unix())
	return err
}

// RevokeVouch revokes an active vouch from voucher for (subjectType, subjectID).
// Returns sql.ErrNoRows when no active vouch exists.
func (s *Store) RevokeVouch(ctx context.Context, subjectType, subjectID, voucher string, at time.Time) error {
	err := changed(s.db.ExecContext(ctx,
		`UPDATE vouches SET revoked_at=? WHERE subject_type=? AND subject_id=? AND voucher=? AND revoked_at IS NULL`,
		at.Unix(), subjectType, subjectID, voucher))
	if errors.Is(err, ErrStale) {
		return sql.ErrNoRows
	}
	return err
}

// voucherCounts is the condition under which vouch row v counts, with VoucherSteward as its one
// argument: the voucher is the steward, or a box that exists, is enabled, and has no owner key or
// an enabled one. Disabling the box's owner key stops its vouches counting; enabling it again
// restores them.
const voucherCounts = `(v.voucher=? OR EXISTS (SELECT 1 FROM boxes b WHERE b.name=v.voucher AND b.disabled=0
  AND (b.owner_key_id='' OR EXISTS (SELECT 1 FROM keys k WHERE k.id=b.owner_key_id AND k.disabled=0))))`

// VoucherCounts reports whether a vouch from voucher would count now (voucherCounts).
func (s *Store) VoucherCounts(ctx context.Context, voucher string) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM (SELECT ? AS voucher) v WHERE `+voucherCounts+`)`,
		voucher, VoucherSteward).Scan(&ok)
	return ok, err
}

// ActiveVouchers returns the sorted list of active vouchers for (subjectType, subjectID): the
// vouches not revoked whose voucher counts (voucherCounts).
func (s *Store) ActiveVouchers(ctx context.Context, subjectType, subjectID string) ([]string, error) {
	var out []string
	err := scanRows(ctx, s.db, scanString(&out),
		`SELECT v.voucher FROM vouches v
		 WHERE v.subject_type=? AND v.subject_id=? AND v.revoked_at IS NULL AND `+voucherCounts+`
		 ORDER BY v.voucher`,
		subjectType, subjectID, VoucherSteward)
	if out == nil {
		out = []string{}
	}
	return out, err
}

// CountActiveVouches returns the number of active vouches for (subjectType, subjectID): the
// vouches not revoked whose voucher counts (voucherCounts).
func (s *Store) CountActiveVouches(ctx context.Context, subjectType, subjectID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM vouches v
		 WHERE v.subject_type=? AND v.subject_id=? AND v.revoked_at IS NULL AND `+voucherCounts,
		subjectType, subjectID, VoucherSteward).Scan(&n)
	return n, err
}

// GivenVouch is one standing vouch a voucher gave: the subject's type, the subject as a person
// names it (the box name, or the key's 6-character label, never its id), and when it was given.
type GivenVouch struct {
	SubjectType, Shown string
	VouchedAt          time.Time
}

// VouchesGiven returns the vouches voucher gave that are not revoked, newest first, for subjects
// that still exist and are enabled: a box by its name, a key by its label. A key without a label
// cannot be named, so it is left out.
func (s *Store) VouchesGiven(ctx context.Context, voucher string) ([]GivenVouch, error) {
	out := []GivenVouch{}
	err := scanRows(ctx, s.db, func(rows *sql.Rows) error {
		var g GivenVouch
		var at int64
		if err := rows.Scan(&g.SubjectType, &g.Shown, &at); err != nil {
			return err
		}
		g.VouchedAt = time.Unix(at, 0).UTC()
		out = append(out, g)
		return nil
	}, `SELECT v.subject_type, COALESCE(k.label, b.name), v.vouched_at FROM vouches v
	    LEFT JOIN keys k ON v.subject_type='key' AND k.id=v.subject_id AND k.disabled=0 AND k.label<>''
	    LEFT JOIN boxes b ON v.subject_type='box' AND b.name=v.subject_id AND b.disabled=0
	    WHERE v.voucher=? AND v.revoked_at IS NULL AND COALESCE(k.label, b.name) IS NOT NULL
	    ORDER BY v.vouched_at DESC, v.subject_type, COALESCE(k.label, b.name)`, voucher)
	return out, err
}

// BoxVouchCountsAll returns the active vouch count for every box that holds at least one active
// vouch whose voucher counts (voucherCounts).
func (s *Store) BoxVouchCountsAll(ctx context.Context) (map[string]int, error) {
	counts := map[string]int{}
	err := scanRows(ctx, s.db, func(rows *sql.Rows) error {
		var box string
		var n int
		if err := rows.Scan(&box, &n); err != nil {
			return err
		}
		counts[box] = n
		return nil
	}, `SELECT v.subject_id, COUNT(*) FROM vouches v
	    WHERE v.subject_type=? AND v.revoked_at IS NULL AND `+voucherCounts+`
	    GROUP BY v.subject_id`, VouchSubjectBox, VoucherSteward)
	return counts, err
}

// keyVouchesGiven counts the key vouches a voucher gave that are not revoked, with the voucher and
// VouchSubjectKey as its arguments. Box and node vouches are left out, and so is whether the key is
// disabled: a vouch for a disabled key still takes a place under the cap.
const keyVouchesGiven = `SELECT COUNT(*) FROM vouches WHERE voucher=? AND subject_type=? AND revoked_at IS NULL`

// KeyVouchesGiven returns the number of key vouches voucher gave that are not revoked
// (keyVouchesGiven), the count the cap in AddKeyVouchCapped reads.
func (s *Store) KeyVouchesGiven(ctx context.Context, voucher string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, keyVouchesGiven, voucher, VouchSubjectKey).Scan(&n)
	return n, err
}

// keyVouchesGivenSince counts the key vouches a voucher gave or restored since a time, revoked ones
// included, with the voucher, VouchSubjectKey and the time (Unix seconds) as its arguments. A
// vouch row holds the time of its latest giving, so a restored vouch counts from the restore.
const keyVouchesGivenSince = `SELECT COUNT(*) FROM vouches WHERE voucher=? AND subject_type=? AND vouched_at>?`

// ErrVouchCap reports that a voucher already holds the most key vouches it may give.
var ErrVouchCap = errors.New("key vouch cap reached")

// ErrVouchDayCap reports that a voucher gave the most key vouches it may give in the window, revoked
// ones included.
var ErrVouchDayCap = errors.New("key vouch cap for the window reached")

// AddKeyVouchCapped gives a key vouch from voucher for keyID, or restores it, in one statement: it
// writes only while voucher holds fewer than limit key vouches that are not revoked
// (keyVouchesGiven) and has given fewer than limit in the window before at, revoked ones included
// (keyVouchesGivenSince), or already holds a standing vouch for keyID. It answers ErrVouchCap when
// the standing count is at the limit and ErrVouchDayCap otherwise. Two vouches given at once cannot
// pass the count together.
func (s *Store) AddKeyVouchCapped(ctx context.Context, keyID, voucher string, at time.Time, limit int, window time.Duration) error {
	since := at.Add(-window).Unix()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO vouches(subject_type, subject_id, voucher, vouched_at, revoked_at)
		 SELECT ?, ?, ?, ?, NULL
		 WHERE ((`+keyVouchesGiven+`) < ? AND (`+keyVouchesGivenSince+`) < ?)
		    OR EXISTS (SELECT 1 FROM vouches WHERE voucher=? AND subject_type=? AND subject_id=? AND revoked_at IS NULL)
		 ON CONFLICT(subject_type, subject_id, voucher)
		 DO UPDATE SET vouched_at=excluded.vouched_at, revoked_at=NULL`,
		VouchSubjectKey, keyID, voucher, at.Unix(),
		voucher, VouchSubjectKey, limit,
		voucher, VouchSubjectKey, since, limit,
		voucher, VouchSubjectKey, keyID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n > 0 {
		return nil
	}
	standing, err := s.KeyVouchesGiven(ctx, voucher)
	if err != nil {
		return err
	}
	if standing >= limit {
		return ErrVouchCap
	}
	return ErrVouchDayCap
}
