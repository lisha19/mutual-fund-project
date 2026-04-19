package analytics

import "github.com/lisha/mutual-fund-project/internal/domain"

// MaxDrawdown returns the worst peak-to-trough decline over points, as a
// negative fraction (e.g. -0.321 for a -32.1% drawdown). Returns 0 for fewer
// than 2 points. Assumes points are in chronological order.
func MaxDrawdown(points []domain.NAVPoint) float64 {
	if len(points) < 2 {
		return 0
	}
	peak := points[0].NAV
	worst := 0.0
	for _, p := range points {
		if p.NAV > peak {
			peak = p.NAV
		}
		if peak > 0 {
			dd := (p.NAV - peak) / peak
			if dd < worst {
				worst = dd
			}
		}
	}
	return worst
}
