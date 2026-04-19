package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/lisha/mutual-fund-project/internal/domain"
)

type SchemesRepo struct{ DB *sql.DB }

func NewSchemesRepo(db *sql.DB) *SchemesRepo { return &SchemesRepo{DB: db} }

func (r *SchemesRepo) Upsert(ctx context.Context, s domain.Scheme) error {
	now := time.Now().Unix()
	_, err := r.DB.ExecContext(ctx, `
		INSERT INTO schemes(code, name, amc, category, scheme_category_raw, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(code) DO UPDATE SET
			name=excluded.name,
			amc=excluded.amc,
			category=excluded.category,
			scheme_category_raw=excluded.scheme_category_raw,
			updated_at=excluded.updated_at
	`, s.Code, s.Name, s.AMC, string(s.Category), s.SchemeCategoryRaw, now, now)
	return err
}

func (r *SchemesRepo) Get(ctx context.Context, code string) (*domain.Scheme, error) {
	row := r.DB.QueryRowContext(ctx, `SELECT code, name, amc, category, COALESCE(scheme_category_raw,''), created_at, updated_at FROM schemes WHERE code=?`, code)
	var s domain.Scheme
	var cat string
	var ca, ua int64
	if err := row.Scan(&s.Code, &s.Name, &s.AMC, &cat, &s.SchemeCategoryRaw, &ca, &ua); err != nil {
		return nil, err
	}
	s.Category = domain.Category(cat)
	s.CreatedAt = time.Unix(ca, 0)
	s.UpdatedAt = time.Unix(ua, 0)
	return &s, nil
}

func (r *SchemesRepo) List(ctx context.Context, category, amc string) ([]domain.Scheme, error) {
	query := `SELECT code, name, amc, category, COALESCE(scheme_category_raw,''), created_at, updated_at FROM schemes WHERE 1=1`
	args := []any{}
	if category != "" {
		query += " AND category=?"
		args = append(args, category)
	}
	if amc != "" {
		query += " AND amc=?"
		args = append(args, amc)
	}
	query += " ORDER BY amc, name"
	rows, err := r.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Scheme
	for rows.Next() {
		var s domain.Scheme
		var cat string
		var ca, ua int64
		if err := rows.Scan(&s.Code, &s.Name, &s.AMC, &cat, &s.SchemeCategoryRaw, &ca, &ua); err != nil {
			return nil, err
		}
		s.Category = domain.Category(cat)
		s.CreatedAt = time.Unix(ca, 0)
		s.UpdatedAt = time.Unix(ua, 0)
		out = append(out, s)
	}
	return out, rows.Err()
}
