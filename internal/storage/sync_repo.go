package storage

import (
	"context"
	"database/sql"
	"time"
)

type SyncRepo struct{ DB *sql.DB }

func NewSyncRepo(db *sql.DB) *SyncRepo { return &SyncRepo{DB: db} }

type SyncState struct {
	Code         string
	LastNAVDate  sql.NullString
	LastSyncAt   sql.NullInt64
	Status       string
	Error        sql.NullString
	Attempts     int
}

func (r *SyncRepo) Get(ctx context.Context, code string) (*SyncState, error) {
	var s SyncState
	err := r.DB.QueryRowContext(ctx, `SELECT code, last_nav_date, last_sync_at, COALESCE(status,''), error, COALESCE(attempts,0) FROM sync_state WHERE code=?`, code).
		Scan(&s.Code, &s.LastNAVDate, &s.LastSyncAt, &s.Status, &s.Error, &s.Attempts)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *SyncRepo) MarkRunning(ctx context.Context, code string) error {
	_, err := r.DB.ExecContext(ctx, `
		INSERT INTO sync_state(code, status, attempts) VALUES(?, 'running', 1)
		ON CONFLICT(code) DO UPDATE SET status='running', attempts=attempts+1, error=NULL
	`, code)
	return err
}

func (r *SyncRepo) MarkOK(ctx context.Context, code string, lastNAVDate time.Time) error {
	_, err := r.DB.ExecContext(ctx, `
		INSERT INTO sync_state(code, status, last_nav_date, last_sync_at, attempts)
		VALUES(?, 'ok', ?, ?, 1)
		ON CONFLICT(code) DO UPDATE SET status='ok', last_nav_date=excluded.last_nav_date, last_sync_at=excluded.last_sync_at, error=NULL
	`, code, lastNAVDate.Format("2006-01-02"), time.Now().Unix())
	return err
}

func (r *SyncRepo) MarkFailed(ctx context.Context, code, errMsg string) error {
	_, err := r.DB.ExecContext(ctx, `
		INSERT INTO sync_state(code, status, error, last_sync_at, attempts) VALUES(?, 'failed', ?, ?, 1)
		ON CONFLICT(code) DO UPDATE SET status='failed', error=excluded.error, last_sync_at=excluded.last_sync_at
	`, code, errMsg, time.Now().Unix())
	return err
}

func (r *SyncRepo) ListAll(ctx context.Context) ([]SyncState, error) {
	rows, err := r.DB.QueryContext(ctx, `SELECT code, last_nav_date, last_sync_at, COALESCE(status,''), error, COALESCE(attempts,0) FROM sync_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SyncState
	for rows.Next() {
		var s SyncState
		if err := rows.Scan(&s.Code, &s.LastNAVDate, &s.LastSyncAt, &s.Status, &s.Error, &s.Attempts); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// PipelineRun row.
type PipelineRun struct {
	ID            int64
	Kind          string
	StartedAt     int64
	FinishedAt    sql.NullInt64
	Status        string
	SchemesDone   int
	SchemesFailed int
	Message       sql.NullString
}

func (r *SyncRepo) StartRun(ctx context.Context, kind string) (int64, error) {
	res, err := r.DB.ExecContext(ctx, `INSERT INTO pipeline_runs(kind, started_at, status) VALUES(?, ?, 'running')`, kind, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (r *SyncRepo) FinishRun(ctx context.Context, id int64, status string, done, failed int, msg string) error {
	_, err := r.DB.ExecContext(ctx, `
		UPDATE pipeline_runs SET finished_at=?, status=?, schemes_done=?, schemes_failed=?, message=? WHERE id=?
	`, time.Now().Unix(), status, done, failed, msg, id)
	return err
}

func (r *SyncRepo) LatestRun(ctx context.Context) (*PipelineRun, error) {
	row := r.DB.QueryRowContext(ctx, `SELECT id, kind, started_at, finished_at, status, schemes_done, schemes_failed, message FROM pipeline_runs ORDER BY started_at DESC LIMIT 1`)
	var p PipelineRun
	if err := row.Scan(&p.ID, &p.Kind, &p.StartedAt, &p.FinishedAt, &p.Status, &p.SchemesDone, &p.SchemesFailed, &p.Message); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &p, nil
}
