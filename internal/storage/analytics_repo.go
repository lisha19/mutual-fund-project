package storage

import (
	"context"
	"database/sql"
)

type AnalyticsRepo struct{ DB *sql.DB }

func NewAnalyticsRepo(db *sql.DB) *AnalyticsRepo { return &AnalyticsRepo{DB: db} }

type AnalyticsRow struct {
	Code           string
	Window         string
	PayloadJSON    string
	ComputedAtUnix int64
	StartDate      string
	EndDate        string
	NAVPoints      int
	RollingPeriods int
	MedianReturn   sql.NullFloat64
	MaxDrawdown    sql.NullFloat64
	Status         string
}

func (r *AnalyticsRepo) Upsert(ctx context.Context, row AnalyticsRow) error {
	_, err := r.DB.ExecContext(ctx, `
		INSERT INTO analytics_cache(code, window, payload_json, computed_at, start_date, end_date, nav_points, rolling_periods, median_return, max_drawdown, status)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(code, window) DO UPDATE SET
			payload_json=excluded.payload_json,
			computed_at=excluded.computed_at,
			start_date=excluded.start_date,
			end_date=excluded.end_date,
			nav_points=excluded.nav_points,
			rolling_periods=excluded.rolling_periods,
			median_return=excluded.median_return,
			max_drawdown=excluded.max_drawdown,
			status=excluded.status
	`, row.Code, row.Window, row.PayloadJSON, row.ComputedAtUnix, row.StartDate, row.EndDate,
		row.NAVPoints, row.RollingPeriods, row.MedianReturn, row.MaxDrawdown, row.Status)
	return err
}

// GetPayload fetches the pre-serialized JSON for a (code, window). Returns ("", false, nil) if absent.
func (r *AnalyticsRepo) GetPayload(ctx context.Context, code, window string) (string, bool, error) {
	var payload string
	err := r.DB.QueryRowContext(ctx, `SELECT payload_json FROM analytics_cache WHERE code=? AND window=?`, code, window).Scan(&payload)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return payload, true, nil
}

// RankEntry is the shape of one row returned from the indexed rank query.
type RankEntry struct {
	Code         string
	Name         string
	AMC          string
	Category     string
	MedianReturn sql.NullFloat64
	MaxDrawdown  sql.NullFloat64
	LatestNAV    sql.NullFloat64
	LatestDate   sql.NullString
}

func (r *AnalyticsRepo) Rank(ctx context.Context, category, window, sortBy string, limit int) ([]RankEntry, int, error) {
	// Total count in category (with analytics computed for this window).
	var total int
	if err := r.DB.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM analytics_cache a
		JOIN schemes s ON s.code=a.code
		WHERE s.category=? AND a.window=? AND a.status='ok'
	`, category, window).Scan(&total); err != nil {
		return nil, 0, err
	}
	orderBy := "a.median_return DESC"
	if sortBy == "max_drawdown" {
		// max_drawdown values are negative; "best" (closest to 0) first.
		orderBy = "a.max_drawdown DESC"
	}
	query := `
		SELECT a.code, s.name, s.amc, s.category, a.median_return, a.max_drawdown,
		       (SELECT nav  FROM nav_history n WHERE n.code=a.code ORDER BY n.date DESC LIMIT 1) AS latest_nav,
		       (SELECT date FROM nav_history n WHERE n.code=a.code ORDER BY n.date DESC LIMIT 1) AS latest_date
		FROM analytics_cache a
		JOIN schemes s ON s.code=a.code
		WHERE s.category=? AND a.window=? AND a.status='ok'
		ORDER BY ` + orderBy + `
		LIMIT ?`
	rows, err := r.DB.QueryContext(ctx, query, category, window, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []RankEntry
	for rows.Next() {
		var e RankEntry
		if err := rows.Scan(&e.Code, &e.Name, &e.AMC, &e.Category, &e.MedianReturn, &e.MaxDrawdown, &e.LatestNAV, &e.LatestDate); err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}
