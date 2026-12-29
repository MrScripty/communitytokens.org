package store

import (
	"context"
	"database/sql"
	"time"
)

// ShowcaseAlert says when the steward was mailed about a version, and when the reminder went, zero while
// it has not.
type ShowcaseAlert struct{ SentAt, RemindedAt time.Time }

// ShowcaseAlerts returns them by revision. A version without one has had no mail, also when it came while an
// older release ran.
func (s *Store) ShowcaseAlerts(ctx context.Context) (map[string]ShowcaseAlert, error) {
	out := map[string]ShowcaseAlert{}
	err := scanRows(ctx, s.db, func(rows *sql.Rows) error {
		var revision string
		var sent int64
		var reminded sql.NullInt64
		err := rows.Scan(&revision, &sent, &reminded)
		a := ShowcaseAlert{SentAt: time.Unix(0, sent).UTC()}
		if reminded.Valid {
			a.RemindedAt = time.Unix(0, reminded.Int64).UTC()
		}
		out[revision] = a
		return err
	}, `SELECT revision,sent_at,reminded_at FROM showcase_alerts`)
	return out, err
}

// MarkShowcaseAlerts notes that one mail, or one reminder, named these versions.
func (s *Store) MarkShowcaseAlerts(ctx context.Context, revisions []string, at time.Time, reminder bool) error {
	query := `INSERT OR IGNORE INTO showcase_alerts(sent_at,revision) VALUES(?,?)`
	if reminder {
		query = `UPDATE showcase_alerts SET reminded_at=? WHERE revision=?`
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		for _, r := range revisions {
			if _, err := tx.ExecContext(ctx, query, at.UnixNano(), r); err != nil {
				return err
			}
		}
		return nil
	})
}

// ShowcaseMailTimes returns when mails went since a time, the oldest first.
func (s *Store) ShowcaseMailTimes(ctx context.Context, since time.Time) ([]time.Time, error) {
	var out []time.Time
	err := scanRows(ctx, s.db, func(rows *sql.Rows) error {
		var at int64
		err := rows.Scan(&at)
		out = append(out, time.Unix(0, at).UTC())
		return err
	}, `SELECT sent_at FROM showcase_alerts WHERE sent_at>=?1 UNION SELECT reminded_at FROM showcase_alerts WHERE reminded_at>=?1 ORDER BY 1`, since.UnixNano())
	return out, err
}
