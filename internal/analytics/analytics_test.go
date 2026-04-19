package analytics

import (
	"math"
	"testing"
	"time"

	"github.com/lisha/mutual-fund-project/internal/domain"
)

func approxEqual(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

func TestPercentileInterpolation(t *testing.T) {
	// Classic spreadsheet-style test: p25/p50/p75 of 1..5 → 2, 3, 4.
	xs := []float64{5, 3, 1, 2, 4}
	if got := Percentile(xs, 25); !approxEqual(got, 2, 1e-9) {
		t.Fatalf("p25: got %v", got)
	}
	if got := Percentile(xs, 50); !approxEqual(got, 3, 1e-9) {
		t.Fatalf("p50: got %v", got)
	}
	if got := Percentile(xs, 75); !approxEqual(got, 4, 1e-9) {
		t.Fatalf("p75: got %v", got)
	}
}

func TestMaxDrawdownKnownSeries(t *testing.T) {
	// Peak at 120, trough at 60 → -50%.
	pts := []domain.NAVPoint{
		{NAV: 100},
		{NAV: 120},
		{NAV: 90},
		{NAV: 60},
		{NAV: 80},
		{NAV: 150},
	}
	got := MaxDrawdown(pts)
	want := -0.50
	if !approxEqual(got, want, 1e-9) {
		t.Fatalf("drawdown: got %v want %v", got, want)
	}
}

func TestRollingReturnsKnownDoubling(t *testing.T) {
	// Build a series where NAV doubles every 365 days exactly.
	// Over a 1Y rolling window, return == 100%, CAGR == 100%.
	start := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	pts := []domain.NAVPoint{}
	nav := 100.0
	for d := 0; d <= 365*3; d++ {
		pts = append(pts, domain.NAVPoint{
			Date: start.AddDate(0, 0, d),
			NAV:  nav * math.Pow(2, float64(d)/365.0),
		})
	}
	rets, cagrs := Rolling(pts, 1)
	if len(rets) == 0 {
		t.Fatal("no rolling periods produced")
	}
	// Every rolling 1Y return should be ~1.0 and every CAGR ~1.0.
	for i := range rets {
		if !approxEqual(rets[i], 1.0, 0.02) {
			t.Fatalf("return[%d]=%v want ~1.0", i, rets[i])
		}
		if !approxEqual(cagrs[i], 1.0, 0.02) {
			t.Fatalf("cagr[%d]=%v want ~1.0", i, cagrs[i])
		}
	}
}

func TestRollingHandlesShortSeries(t *testing.T) {
	start := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	pts := []domain.NAVPoint{
		{Date: start, NAV: 100},
		{Date: start.AddDate(0, 6, 0), NAV: 110},
	}
	rets, _ := Rolling(pts, 1)
	if len(rets) != 0 {
		t.Fatalf("expected 0 rolling periods in too-short series, got %d", len(rets))
	}
}

func TestRound1(t *testing.T) {
	if got := Round1(22.347); got != 22.3 {
		t.Fatalf("round: %v", got)
	}
	if got := Round1(-32.15); got != -32.2 {
		t.Fatalf("round neg: %v", got)
	}
}
