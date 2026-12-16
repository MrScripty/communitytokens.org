package store

import (
	"context"
	"database/sql"
)

// MCPCount is the number of directory tool calls the gateway answered on one UTC day for one tool,
// with or without a key. It holds counts alone.
type MCPCount struct {
	Day, Tool string
	Keyed     bool
	Calls     int
}

// CountMCP adds one call to the row for day, tool and keyed, creating it at one.
func (s *Store) CountMCP(ctx context.Context, day, tool string, keyed bool) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO mcp_counts(day,tool,keyed,calls) VALUES(?,?,?,1)
ON CONFLICT(day,tool,keyed) DO UPDATE SET calls=calls+1`, day, tool, keyed)
	return err
}

// MCPCounts returns the rows from sinceDay (YYYY-MM-DD) on, ordered by day, tool and keyed.
func (s *Store) MCPCounts(ctx context.Context, sinceDay string) ([]MCPCount, error) {
	var out []MCPCount
	err := scanRows(ctx, s.db, func(rows *sql.Rows) error {
		var c MCPCount
		if err := rows.Scan(&c.Day, &c.Tool, &c.Keyed, &c.Calls); err != nil {
			return err
		}
		out = append(out, c)
		return nil
	}, `SELECT day,tool,keyed,calls FROM mcp_counts WHERE day>=? ORDER BY day,tool,keyed`, sinceDay)
	return out, err
}
