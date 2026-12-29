package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// What opens the steward's desk (ADR 0090): the codes that register a passkey, the passkeys, and the
// sessions. Codes and sessions are stored as hashes.

// DeskPasskey is one registered passkey. Credential is its record as JSON, the public key among it.
type DeskPasskey struct {
	ID                int64
	Label             string
	CredentialID      []byte
	Credential        string
	CreatedAt, UsedAt time.Time // UsedAt is zero until it opened the desk
}

// AddDeskCode keeps the hash of a code that registers one passkey until expires.
func (s *Store) AddDeskCode(ctx context.Context, hash, label string, expires time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO desk_codes(hash,label,expires_at) VALUES(?,?,?)`, hash, label, expires.UnixNano())
	return err
}

// DeskCode returns the label of a code that works now, or ErrNoRows. Wrong ones count for nothing: whoever
// guesses could otherwise end the steward's code, and the length of a code keeps guessing hopeless.
func (s *Store) DeskCode(ctx context.Context, hash string, now time.Time) (string, error) {
	var label string
	err := s.db.QueryRowContext(ctx, `SELECT label FROM desk_codes WHERE hash=? AND expires_at>?`, hash, now.UnixNano()).Scan(&label)
	return label, err
}

// AddDeskPasskey keeps a passkey under the label of the code, which is used up with it. ErrNoRows when the
// code no longer works.
func (s *Store) AddDeskPasskey(ctx context.Context, code string, k DeskPasskey, now time.Time) (int64, error) {
	var id int64
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var label string
		if err := tx.QueryRowContext(ctx, `DELETE FROM desk_codes WHERE hash=? AND expires_at>? RETURNING label`, code, now.UnixNano()).Scan(&label); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `INSERT INTO desk_passkeys(label,credential_id,credential,created_at) VALUES(?,?,?,?) RETURNING id`,
			label, k.CredentialID, k.Credential, k.CreatedAt.UnixNano()).Scan(&id)
	})
	return id, err
}

// DeskPasskeys lists the passkeys, the oldest first.
func (s *Store) DeskPasskeys(ctx context.Context) ([]DeskPasskey, error) {
	var out []DeskPasskey
	err := scanRows(ctx, s.db, func(rows *sql.Rows) error {
		var k DeskPasskey
		var created, used int64
		err := rows.Scan(&k.ID, &k.Label, &k.CredentialID, &k.Credential, &created, &used)
		k.CreatedAt = time.Unix(0, created).UTC()
		if used != 0 {
			k.UsedAt = time.Unix(0, used).UTC()
		}
		out = append(out, k)
		return err
	}, `SELECT id,label,credential_id,credential,created_at,used_at FROM desk_passkeys ORDER BY id`)
	return out, err
}

// RemoveDeskPasskey ends a passkey and its sessions, or returns ErrNoRows when there is none of that number.
func (s *Store) RemoveDeskPasskey(ctx context.Context, id int64) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM desk_sessions WHERE passkey=?`, id); err != nil {
			return err
		}
		err := changed(tx.ExecContext(ctx, `DELETE FROM desk_passkeys WHERE id=?`, id))
		if errors.Is(err, ErrStale) {
			return ErrNoRows
		}
		return err
	})
}

// OpenDesk begins a session for a passkey that was checked, and keeps its record as it stands after the
// check. ErrNoRows when the passkey was removed meanwhile.
func (s *Store) OpenDesk(ctx context.Context, k DeskPasskey, session string, now, until time.Time) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		err := changed(tx.ExecContext(ctx, `UPDATE desk_passkeys SET credential=?, used_at=? WHERE id=?`, k.Credential, now.UnixNano(), k.ID))
		if errors.Is(err, ErrStale) {
			return ErrNoRows
		} else if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO desk_sessions(hash,passkey,expires_at) VALUES(?,?,?)`, session, k.ID, until.UnixNano())
		return err
	})
}

// DeskSession returns the number of the passkey that opened a session and until when it lasts, or ErrNoRows
// when it is over.
func (s *Store) DeskSession(ctx context.Context, hash string, now time.Time) (passkey int64, until time.Time, err error) {
	var ns int64
	if err := s.db.QueryRowContext(ctx, `SELECT passkey,expires_at FROM desk_sessions WHERE hash=? AND expires_at>?`, hash, now.UnixNano()).Scan(&passkey, &ns); err != nil {
		return 0, time.Time{}, err
	}
	return passkey, time.Unix(0, ns).UTC(), nil
}

// KeepDeskSession lets a session that is open now last until then. One that was closed meanwhile stays closed.
func (s *Store) KeepDeskSession(ctx context.Context, hash string, now, until time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE desk_sessions SET expires_at=? WHERE hash=? AND expires_at>?`, until.UnixNano(), hash, now.UnixNano())
	return err
}

// CloseDesk ends one session.
func (s *Store) CloseDesk(ctx context.Context, hash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM desk_sessions WHERE hash=?`, hash)
	return err
}

// CloseDeskSessions ends every session and returns how many there were.
func (s *Store) CloseDeskSessions(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM desk_sessions`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
