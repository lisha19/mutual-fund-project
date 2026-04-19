package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/lisha/mutual-fund-project/internal/analytics"
	"github.com/lisha/mutual-fund-project/internal/cache"
	"github.com/lisha/mutual-fund-project/internal/domain"
	"github.com/lisha/mutual-fund-project/internal/ratelimit"
	"github.com/lisha/mutual-fund-project/internal/storage"
)

type memStore struct{ events []int64 }

func (m *memStore) LoadSince(_ context.Context, sinceMs int64) ([]int64, error) {
	out := []int64{}
	for _, e := range m.events {
		if e > sinceMs {
			out = append(out, e)
		}
	}
	return out, nil
}
func (m *memStore) Insert(_ context.Context, ts int64) error    { m.events = append(m.events, ts); return nil }
func (m *memStore) PurgeBefore(_ context.Context, _ int64) error { return nil }

// setupAPI seeds a fully-pre-computed DB so we can measure handler latency
// without hitting the external API.
func setupAPI(t *testing.T) *httptest.Server {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "t.db")
	db, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	schemes := storage.NewSchemesRepo(db)
	nav := storage.NewNAVRepo(db)
	ar := storage.NewAnalyticsRepo(db)
	syncRepo := storage.NewSyncRepo(db)
	eng := analytics.NewEngine(schemes, nav, ar)

	// Seed 5 schemes across 2 categories.
	ctx := context.Background()
	amcs := []string{"Axis Mutual Fund", "HDFC Mutual Fund", "SBI Mutual Fund", "Kotak Mahindra Mutual Fund", "ICICI Prudential Mutual Fund"}
	for i, amc := range amcs {
		code := fmt.Sprintf("10%02d", i)
		cat := domain.CategoryMidCap
		if i%2 == 1 {
			cat = domain.CategorySmallCap
		}
		_ = schemes.Upsert(ctx, domain.Scheme{Code: code, Name: amc + " " + string(cat) + " Direct Growth", AMC: amc, Category: cat})
		// Seed a small NAV series and an analytics_cache row.
		pts := make([]domain.NAVPoint, 0, 365*3)
		base := time.Date(2022, 1, 1, 0, 0, 0, 0, time.UTC)
		for d := 0; d < 365*3; d++ {
			pts = append(pts, domain.NAVPoint{Date: base.AddDate(0, 0, d), NAV: 100 + float64(d)*0.1 + float64(i)})
		}
		_, _ = nav.BulkInsert(ctx, code, pts)
		s, _ := schemes.Get(ctx, code)
		_ = eng.ComputeForScheme(ctx, *s)
	}

	limiter, _ := ratelimit.New(ctx, &memStore{}, ratelimit.Limits{PerSecond: 2, PerMinute: 50, PerHour: 300})
	srv := &Server{
		Schemes: schemes, NAV: nav, Analytics: ar, SyncRepo: syncRepo, Engine: eng,
		Cache:   cache.New(64),
		Limiter: limiter,
	}
	// Pipeline is nil for these read-only tests; handlers that touch it aren't exercised.
	return httptest.NewServer(srv.Router())
}

func TestGetFunds(t *testing.T) {
	srv := setupAPI(t)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/funds")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	var body struct {
		Count int `json:"count"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if body.Count != 5 {
		t.Fatalf("want 5 funds, got %d", body.Count)
	}
}

func TestAnalyticsEndpoint(t *testing.T) {
	srv := setupAPI(t)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/funds/1000/analytics?window=1Y")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status %d body=%s", resp.StatusCode, b)
	}
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if body["window"] != "1Y" {
		t.Fatalf("bad window in response: %v", body["window"])
	}
	if _, ok := body["rolling_returns"]; !ok {
		t.Fatalf("missing rolling_returns; body=%v", body)
	}
}

func TestRankEndpoint(t *testing.T) {
	srv := setupAPI(t)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/funds/rank?category=Equity:%20Mid%20Cap&window=1Y&sort_by=median_return&limit=10")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	var body struct {
		Funds []map[string]any `json:"funds"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if len(body.Funds) == 0 {
		t.Fatal("rank returned 0 funds")
	}
}

// TestAPILatency ensures p95 of 200 requests is <200ms on a pre-warmed DB.
func TestAPILatency(t *testing.T) {
	srv := setupAPI(t)
	defer srv.Close()
	endpoints := []string{
		"/funds",
		"/funds/1000",
		"/funds/1000/analytics?window=3Y",
		"/funds/rank?category=Equity:%20Mid%20Cap&window=3Y&sort_by=median_return&limit=5",
	}
	client := &http.Client{Timeout: 2 * time.Second}
	for _, ep := range endpoints {
		// Warm the cache.
		resp, err := client.Get(srv.URL + ep)
		if err != nil {
			t.Fatalf("%s: %v", ep, err)
		}
		resp.Body.Close()

		durs := make([]time.Duration, 0, 200)
		for i := 0; i < 200; i++ {
			start := time.Now()
			resp, err := client.Get(srv.URL + ep)
			if err != nil {
				t.Fatalf("%s: %v", ep, err)
			}
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			durs = append(durs, time.Since(start))
		}
		sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
		p95 := durs[int(float64(len(durs))*0.95)]
		if p95 > 200*time.Millisecond {
			t.Fatalf("%s: p95=%v exceeds 200ms", ep, p95)
		}
		t.Logf("%s p95=%v", ep, p95)
	}
}
