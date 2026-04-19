package analytics

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/lisha/mutual-fund-project/internal/domain"
	"github.com/lisha/mutual-fund-project/internal/storage"
)

type Engine struct {
	schemes *storage.SchemesRepo
	nav     *storage.NAVRepo
	cache   *storage.AnalyticsRepo
	logger  zerolog.Logger
}

func NewEngine(schemes *storage.SchemesRepo, nav *storage.NAVRepo, cache *storage.AnalyticsRepo) *Engine {
	return &Engine{
		schemes: schemes,
		nav:     nav,
		cache:   cache,
		logger:  log.With().Str("component", "analytics").Logger(),
	}
}

// ComputeAll computes and persists analytics for every (scheme, window) in scope.
// Safe to call after every sync — it overwrites existing rows atomically.
func (e *Engine) ComputeAll(ctx context.Context) error {
	schemes, err := e.schemes.List(ctx, "", "")
	if err != nil {
		return err
	}
	for _, s := range schemes {
		if err := e.ComputeForScheme(ctx, s); err != nil {
			e.logger.Warn().Err(err).Str("code", s.Code).Msg("analytics.scheme_failed")
		}
	}
	return nil
}

// ComputeForScheme loads the full NAV series once and computes all 4 windows.
func (e *Engine) ComputeForScheme(ctx context.Context, s domain.Scheme) error {
	series, err := e.nav.Series(ctx, s.Code, time.Time{}, time.Time{})
	if err != nil {
		return err
	}
	for _, w := range domain.AllWindows() {
		if err := e.computeOne(ctx, s, w, series); err != nil {
			return err
		}
	}
	return nil
}

// computeOne slices the series to the window, runs rolling/drawdown/CAGR, and
// writes the result into the analytics cache.
func (e *Engine) computeOne(ctx context.Context, s domain.Scheme, w domain.Window, series []domain.NAVPoint) error {
	years := w.Years()
	result := domain.AnalyticsResult{
		FundCode:   s.Code,
		FundName:   s.Name,
		Category:   s.Category,
		AMC:        s.AMC,
		Window:     w,
		ComputedAt: time.Now().UTC(),
	}

	if len(series) < 2 {
		result.Status = "insufficient_history"
		return e.persist(ctx, result, 0, 0)
	}

	// Slice the series to the last `years` calendar years ending at the latest NAV.
	latest := series[len(series)-1].Date
	start := latest.AddDate(-years, 0, 0)
	windowed := series
	// binary search would be ideal; linear is fine for ~25k rows.
	for i, p := range series {
		if !p.Date.Before(start) {
			windowed = series[i:]
			break
		}
	}

	result.DataAvailability = domain.DataAvailability{
		StartDate:     windowed[0].Date.Format("2006-01-02"),
		EndDate:       windowed[len(windowed)-1].Date.Format("2006-01-02"),
		TotalDays:     int(windowed[len(windowed)-1].Date.Sub(windowed[0].Date).Hours() / 24),
		NAVDataPoints: len(windowed),
	}

	// Compute rolling over the full series (not just the window) because rolling
	// windows *inside* a 3Y window would be absurdly short. The spec's sample
	// shows 2513 NAV points spanning 3644 days for a 3Y window — i.e. the full
	// history is used as the basis and the window just frames the *reporting*
	// slice. Our interpretation: rolling returns/CAGR span `years` each, over
	// every valid start date in the full series.
	returns, cagrs := Rolling(series, years)
	result.RollingPeriodsAnalyzed = len(returns)

	if len(returns) == 0 {
		result.Status = "insufficient_history"
		return e.persist(ctx, result, 0, 0)
	}

	rMin, rMax := MinMax(returns)
	cMin, cMax := MinMax(cagrs)
	result.RollingReturns = &domain.Stats{
		Min:    Round1(rMin * 100),
		Max:    Round1(rMax * 100),
		Median: Round1(Percentile(returns, 50) * 100),
		P25:    Round1(Percentile(returns, 25) * 100),
		P75:    Round1(Percentile(returns, 75) * 100),
	}
	result.CAGR = &domain.Stats{
		Min:    Round1(cMin * 100),
		Max:    Round1(cMax * 100),
		Median: Round1(Percentile(cagrs, 50) * 100),
	}
	dd := Round1(MaxDrawdown(windowed) * 100)
	result.MaxDrawdown = &dd
	result.Status = "ok"
	return e.persist(ctx, result, result.RollingReturns.Median, dd)
}

func (e *Engine) persist(ctx context.Context, r domain.AnalyticsResult, median, dd float64) error {
	payload, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("marshal analytics: %w", err)
	}
	row := storage.AnalyticsRow{
		Code:           r.FundCode,
		Window:         string(r.Window),
		PayloadJSON:    string(payload),
		ComputedAtUnix: r.ComputedAt.Unix(),
		StartDate:      r.DataAvailability.StartDate,
		EndDate:        r.DataAvailability.EndDate,
		NAVPoints:      r.DataAvailability.NAVDataPoints,
		RollingPeriods: r.RollingPeriodsAnalyzed,
		Status:         r.Status,
	}
	if r.Status == "ok" {
		row.MedianReturn = sql.NullFloat64{Float64: median, Valid: true}
		row.MaxDrawdown = sql.NullFloat64{Float64: dd, Valid: true}
	}
	return e.cache.Upsert(ctx, row)
}
