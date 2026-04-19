// Package pipeline orchestrates the NAV ingestion lifecycle: backfill, daily
// incremental sync, and manual triggers. A single instance is shared across
// callers; runs are serialized through a mutex so we never have two concurrent
// syncs stepping on each other's rate budget.
package pipeline

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/lisha/mutual-fund-project/internal/analytics"
	"github.com/lisha/mutual-fund-project/internal/client"
	"github.com/lisha/mutual-fund-project/internal/domain"
	"github.com/lisha/mutual-fund-project/internal/storage"
)

type Pipeline struct {
	client    *client.Client
	schemes   *storage.SchemesRepo
	nav       *storage.NAVRepo
	syncRepo  *storage.SyncRepo
	analytics *analytics.Engine
	logger    zerolog.Logger

	mu      sync.Mutex // serializes whole runs
	running bool
}

func New(c *client.Client, schemes *storage.SchemesRepo, nav *storage.NAVRepo, sr *storage.SyncRepo, an *analytics.Engine) *Pipeline {
	return &Pipeline{
		client:    c,
		schemes:   schemes,
		nav:       nav,
		syncRepo:  sr,
		analytics: an,
		logger:    log.With().Str("component", "pipeline").Logger(),
	}
}

// RunKind is "backfill" | "incremental".
type RunKind string

const (
	KindBackfill    RunKind = "backfill"
	KindIncremental RunKind = "incremental"
)

// Run executes a full pass: syncs every scheme, then recomputes analytics.
// Returns (runID, schemesUpdated, error). If another run is in progress, it is
// debounced — the call blocks on the mutex and runs only when the previous
// run is finished.
func (p *Pipeline) Run(ctx context.Context, kind RunKind) (int64, int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.running = true
	defer func() { p.running = false }()

	runID, err := p.syncRepo.StartRun(ctx, string(kind))
	if err != nil {
		return 0, 0, err
	}

	schemes, err := p.schemes.List(ctx, "", "")
	if err != nil {
		_ = p.syncRepo.FinishRun(ctx, runID, "failed", 0, 0, err.Error())
		return runID, 0, err
	}

	done, failed := 0, 0
	for _, s := range schemes {
		if err := ctx.Err(); err != nil {
			_ = p.syncRepo.FinishRun(ctx, runID, "failed", done, failed, err.Error())
			return runID, done, err
		}
		if err := p.syncOne(ctx, s, kind); err != nil {
			p.logger.Warn().Err(err).Str("code", s.Code).Msg("pipeline.scheme_failed")
			_ = p.syncRepo.MarkFailed(ctx, s.Code, err.Error())
			failed++
			continue
		}
		done++
	}

	// Recompute analytics regardless of individual failures (partial data is
	// still usable). Analytics failures are logged but don't fail the run.
	if err := p.analytics.ComputeAll(ctx); err != nil {
		p.logger.Warn().Err(err).Msg("pipeline.analytics_failed")
	}

	status := "ok"
	if failed > 0 && done == 0 {
		status = "failed"
	} else if failed > 0 {
		status = "partial"
	}
	msg := fmt.Sprintf("done=%d failed=%d", done, failed)
	if err := p.syncRepo.FinishRun(ctx, runID, status, done, failed, msg); err != nil {
		p.logger.Warn().Err(err).Msg("pipeline.finish_err")
	}
	return runID, done, nil
}

// syncOne fetches one scheme's NAV history and upserts any new rows.
// Because mfapi returns the full history in a single response, backfill and
// incremental share the same logic — INSERT OR IGNORE makes re-fetches cheap.
func (p *Pipeline) syncOne(ctx context.Context, s domain.Scheme, kind RunKind) error {
	if err := p.syncRepo.MarkRunning(ctx, s.Code); err != nil {
		return err
	}
	resp, err := p.client.NAV(ctx, s.Code)
	if err != nil {
		return fmt.Errorf("fetch nav: %w", err)
	}
	if len(resp.Data) == 0 {
		// Treat empty responses as an error so we retry next cycle rather than
		// silently mark ok with no data.
		return fmt.Errorf("mfapi returned empty NAV series")
	}
	points := make([]domain.NAVPoint, 0, len(resp.Data))
	for _, d := range resp.Data {
		t, err := time.Parse("02-01-2006", d.Date)
		if err != nil {
			continue
		}
		nav, err := strconv.ParseFloat(strings.TrimSpace(d.NAV), 64)
		if err != nil {
			continue
		}
		points = append(points, domain.NAVPoint{Date: t, NAV: nav})
	}
	inserted, err := p.nav.BulkInsert(ctx, s.Code, points)
	if err != nil {
		return fmt.Errorf("store nav: %w", err)
	}
	// find the latest date actually stored
	latest := points[0].Date
	for _, p := range points[1:] {
		if p.Date.After(latest) {
			latest = p.Date
		}
	}
	if err := p.syncRepo.MarkOK(ctx, s.Code, latest); err != nil {
		return err
	}
	p.logger.Info().
		Str("code", s.Code).
		Str("kind", string(kind)).
		Int("new_rows", inserted).
		Int("total_rows", len(points)).
		Str("latest", latest.Format("2006-01-02")).
		Msg("pipeline.scheme_ok")
	return nil
}

// IsRunning reports whether a sync is in progress (best-effort, for /sync/status).
func (p *Pipeline) IsRunning() bool {
	// A non-blocking TryLock keeps the check cheap for the status endpoint.
	if p.mu.TryLock() {
		p.mu.Unlock()
		return false
	}
	return true
}
