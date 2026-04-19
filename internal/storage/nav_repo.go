package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/lisha/mutual-fund-project/internal/domain"
)

type NAVRepo struct{ DB *sql.DB }

func NewNAVRepo(db *sql.DB) *NAVRepo { return &NAVRepo{DB: db} }

// BulkInsert inserts NAV rows with INSERT OR IGNORE semantics inside a single txn.
// Returns how many rows were actually new.
func (r *NAVRepo) BulkInsert(ctx context.Context, code string, points []domain.NAVPoint) (int, error) {
	if len(points) == 0 {
		return 0, nil
	}
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO nav_history(code, date, nav) VALUES(?,?,?)`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	inserted := 0
	for _, p := range points {
		res, err := stmt.ExecContext(ctx, code, p.Date.Format("2006-01-02"), p.NAV)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		inserted += int(n)
	}
	return inserted, tx.Commit()
}

// Latest returns the most recent NAV row for a scheme, or (nil, sql.ErrNoRows).
func (r *NAVRepo) Latest(ctx context.Context, code string) (*domain.NAVPoint, error) {
	row := r.DB.QueryRowContext(ctx, `SELECT date, nav FROM nav_history WHERE code=? ORDER BY date DESC LIMIT 1`, code)
	var dateStr string
	var nav float64
	if err := row.Scan(&dateStr, &nav); err != nil {
		return nil, err
	}
	d, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		return nil, err
	}
	return &domain.NAVPoint{Date: d, NAV: nav}, nil
}

// Series returns all NAV points for a scheme in ascending date order, optionally
// filtered to [from, to] inclusive (zero time = unbounded).
func (r *NAVRepo) Series(ctx context.Context, code string, from, to time.Time) ([]domain.NAVPoint, error) {
	query := `SELECT date, nav FROM nav_history WHERE code=?`
	args := []any{code}
	if !from.IsZero() {
		query += " AND date>=?"
		args = append(args, from.Format("2006-01-02"))
	}
	if !to.IsZero() {
		query += " AND date<=?"
		args = append(args, to.Format("2006-01-02"))
	}
	query += " ORDER BY date ASC"
	rows, err := r.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.NAVPoint
	for rows.Next() {
		var dateStr string
		var nav float64
		if err := rows.Scan(&dateStr, &nav); err != nil {
			return nil, err
		}
		d, err := time.Parse("2006-01-02", dateStr)
		if err != nil {
			return nil, err
		}
		out = append(out, domain.NAVPoint{Date: d, NAV: nav})
	}
	return out, rows.Err()
}

// Count returns the number of NAV rows for a scheme.
func (r *NAVRepo) Count(ctx context.Context, code string) (int, error) {
	var n int
	err := r.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM nav_history WHERE code=?`, code).Scan(&n)
	return n, err
}
