package ratelimit

import (
	"context"
	"database/sql"
)

// SQLStore persists rate-limiter events in the rl_events table.
type SQLStore struct{ DB *sql.DB }

func NewSQLStore(db *sql.DB) *SQLStore { return &SQLStore{DB: db} }

func (s *SQLStore) LoadSince(ctx context.Context, sinceMs int64) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT ts_unix_ms FROM rl_events WHERE ts_unix_ms > ? ORDER BY ts_unix_ms ASC`, sinceMs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var t int64
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *SQLStore) Insert(ctx context.Context, tsMs int64) error {
	// PRIMARY KEY collision is astronomically unlikely (ms clock), but OR IGNORE
	// prevents a crash if two events claim the same tick.
	_, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO rl_events(ts_unix_ms) VALUES(?)`, tsMs)
	return err
}

func (s *SQLStore) PurgeBefore(ctx context.Context, beforeMs int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM rl_events WHERE ts_unix_ms <= ?`, beforeMs)
	return err
}
