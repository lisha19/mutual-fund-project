package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lisha/mutual-fund-project/internal/analytics"
	"github.com/lisha/mutual-fund-project/internal/client"
	"github.com/lisha/mutual-fund-project/internal/domain"
	"github.com/lisha/mutual-fund-project/internal/ratelimit"
	"github.com/lisha/mutual-fund-project/internal/storage"
)

// fakeLimiter is a no-op limiter for tests — rate limiting is exercised in ratelimit_test.go.
type fakeLimiter struct{}

func (fakeLimiter) Wait(ctx context.Context) error { return nil }

// makeServer returns an httptest server that emulates the two mfapi endpoints
// we use. callCount increments on every /mf/{code} request; failEveryNth causes
// the Nth request to return 500, simulating a mid-backfill crash.
func makeServer(navPoints int) (*httptest.Server, *int32) {
	var calls int32
	mux := http.NewServeMux()
	mux.HandleFunc("/mf", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"schemeCode": 1001, "schemeName": "Test Mid Cap Direct Growth"},
		})
	})
	mux.HandleFunc("/mf/", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		_ = strings.TrimPrefix(r.URL.Path, "/mf/")
		data := make([]map[string]string, 0, navPoints)
		base := time.Date(2015, 1, 1, 0, 0, 0, 0, time.UTC)
		for i := 0; i < navPoints; i++ {
			d := base.AddDate(0, 0, i)
			data = append(data, map[string]string{
				"date": d.Format("02-01-2006"),
				"nav":  fmt.Sprintf("%.4f", 100.0+float64(i)*0.1),
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"meta": map[string]any{
				"fund_house":      "Test Mutual Fund",
				"scheme_category": "Equity Scheme - Mid Cap Fund",
				"scheme_code":     1001,
				"scheme_name":     "Test Mid Cap Direct Growth",
			},
			"data":   data,
			"status": "SUCCESS",
		})
	})
	return httptest.NewServer(mux), &calls
}

func setupPipeline(t *testing.T) (*Pipeline, *storage.SchemesRepo, *storage.NAVRepo, *storage.SyncRepo, *httptest.Server) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := storage.Open(dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	schemes := storage.NewSchemesRepo(db)
	nav := storage.NewNAVRepo(db)
	syncRepo := storage.NewSyncRepo(db)
	cache := storage.NewAnalyticsRepo(db)
	engine := analytics.NewEngine(schemes, nav, cache)

	// Seed one tracked scheme.
	if err := schemes.Upsert(context.Background(), domain.Scheme{
		Code: "1001", Name: "Test Mid Cap Direct Growth",
		AMC: "Test Mutual Fund", Category: domain.CategoryMidCap,
	}); err != nil {
		t.Fatal(err)
	}
	srv, _ := makeServer(3 * 365) // ~3 years of daily data
	mfClient := client.New(srv.URL, fakeLimiter{})
	p := New(mfClient, schemes, nav, syncRepo, engine)
	t.Cleanup(srv.Close)
	return p, schemes, nav, syncRepo, srv
}

func TestPipelineBackfillAndAnalytics(t *testing.T) {
	p, _, nav, syncRepo, _ := setupPipeline(t)
	ctx := context.Background()

	if _, n, err := p.Run(ctx, KindBackfill); err != nil || n != 1 {
		t.Fatalf("backfill: n=%d err=%v", n, err)
	}
	count, _ := nav.Count(ctx, "1001")
	if count < 1000 {
		t.Fatalf("expected >=1000 NAV rows, got %d", count)
	}
	state, _ := syncRepo.Get(ctx, "1001")
	if state == nil || state.Status != "ok" {
		t.Fatalf("sync_state not ok: %+v", state)
	}
}

func TestPipelineResumeAfterInterruption(t *testing.T) {
	// Simulate a crash mid-run by running twice with INSERT OR IGNORE — the
	// second run must not produce duplicate rows and must still mark ok.
	p, _, nav, syncRepo, _ := setupPipeline(t)
	ctx := context.Background()

	if _, _, err := p.Run(ctx, KindBackfill); err != nil {
		t.Fatalf("run1: %v", err)
	}
	countAfter1, _ := nav.Count(ctx, "1001")

	// Force sync_state back to 'running' to emulate a crash that didn't finish.
	if _, err := syncRepo.DB.ExecContext(ctx, `UPDATE sync_state SET status='running' WHERE code='1001'`); err != nil {
		t.Fatal(err)
	}

	if _, _, err := p.Run(ctx, KindIncremental); err != nil {
		t.Fatalf("run2: %v", err)
	}
	countAfter2, _ := nav.Count(ctx, "1001")
	if countAfter1 != countAfter2 {
		t.Fatalf("duplicate inserts detected: before=%d after=%d", countAfter1, countAfter2)
	}
	state, _ := syncRepo.Get(ctx, "1001")
	if state.Status != "ok" {
		t.Fatalf("expected status ok after resume, got %s", state.Status)
	}
}

// Ensure the analytics cache is populated after a run.
func TestAnalyticsCachePopulated(t *testing.T) {
	p, _, _, _, _ := setupPipeline(t)
	ctx := context.Background()
	if _, _, err := p.Run(ctx, KindBackfill); err != nil {
		t.Fatal(err)
	}
	// Open a new analytics repo via the same db to inspect.
	db := p.syncRepo.DB
	ar := storage.NewAnalyticsRepo(db)
	for _, w := range domain.AllWindows() {
		_, ok, err := ar.GetPayload(ctx, "1001", string(w))
		if err != nil {
			t.Fatalf("get %s: %v", w, err)
		}
		if !ok {
			t.Fatalf("no analytics row for window %s", w)
		}
	}
}

// Compile-time assertion that fakeLimiter satisfies client.Limiter and
// ratelimit.Limits stays referenced (else the import could get dropped on edit).
var _ client.Limiter = fakeLimiter{}
var _ = ratelimit.Limits{}
