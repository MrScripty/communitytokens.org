package store

import (
	"context"
	"database/sql"
	"time"
)

// HopTiming is one served call's per-hop marks with its box and model, as admin timings reads
// them.
type HopTiming struct {
	Box, Model string
	Hops
}

// sqlHopTimings reads the marks of the 2xx calls of non-test boxes that arrived at or after a time.
// It searches usage_ts; the caller groups and sorts the rows.
const sqlHopTimings = `SELECT box, model, queue_ms, sent_ms, first_byte_ms, first_reasoning_ms, first_content_ms,
last_byte_ms, streamed, agent_engine_sent_ms, agent_engine_first_byte_ms
FROM usage WHERE ts>=? AND status BETWEEN 200 AND 299 AND test=0`

// HopTimings returns the per-hop marks of every 2xx call that arrived at or after since, test
// rows left out, in no set order. A row written before the marks existed has every mark nil.
func (s *Store) HopTimings(ctx context.Context, since time.Time) ([]HopTiming, error) {
	out := []HopTiming{}
	err := scanRows(ctx, s.db, func(rows *sql.Rows) error {
		var h HopTiming
		var q, sent, first, reason, content, last, eSent, eFirst sql.NullInt64
		var streamed sql.NullBool
		if err := rows.Scan(&h.Box, &h.Model, &q, &sent, &first, &reason, &content, &last, &streamed, &eSent, &eFirst); err != nil {
			return err
		}
		h.QueueMS, h.SentMS, h.FirstByteMS, h.FirstReasoningMS = intPtr(q), intPtr(sent), intPtr(first), intPtr(reason)
		h.FirstContentMS, h.LastByteMS = intPtr(content), intPtr(last)
		h.AgentEngineSentMS, h.AgentEngineFirstByteMS = intPtr(eSent), intPtr(eFirst)
		if streamed.Valid {
			v := streamed.Bool
			h.Streamed = &v
		}
		out = append(out, h)
		return nil
	}, sqlHopTimings, since.Unix())
	return out, err
}
