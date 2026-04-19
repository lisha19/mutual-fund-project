package analytics

import (
	"math"
	"sort"

	"github.com/lisha/mutual-fund-project/internal/domain"
)

// Rolling computes, for every valid start date d in points such that d+years
// also falls within the series, two parallel slices:
//   - returns[i] = navs_end/navs_start - 1            (total return over the window)
//   - cagrs[i]   = (navs_end/navs_start)^(1/years) - 1 (annualized)
//
// "d+years" is resolved by finding the nearest trading day at or after the
// target date via binary search. If no such end-point exists in the series,
// the start date is skipped.
//
// Values are returned as raw fractions (e.g. 0.223 for 22.3%). Callers
// multiply by 100 for percentage display.
func Rolling(points []domain.NAVPoint, years int) (returns, cagrs []float64) {
	if years <= 0 || len(points) < 2 {
		return nil, nil
	}
	dates := make([]int64, len(points))
	for i, p := range points {
		dates[i] = p.Date.Unix()
	}
	for i := 0; i < len(points); i++ {
		startDate := points[i].Date
		targetUnix := startDate.AddDate(years, 0, 0).Unix()
		// find smallest j with dates[j] >= targetUnix (nearest trading day on/after target)
		j := sort.Search(len(dates), func(k int) bool { return dates[k] >= targetUnix })
		if j >= len(dates) {
			break // every subsequent i would also fail
		}
		startNAV := points[i].NAV
		endNAV := points[j].NAV
		if startNAV <= 0 {
			continue
		}
		r := endNAV/startNAV - 1
		c := math.Pow(endNAV/startNAV, 1.0/float64(years)) - 1
		if math.IsNaN(r) || math.IsInf(r, 0) || math.IsNaN(c) || math.IsInf(c, 0) {
			continue
		}
		returns = append(returns, r)
		cagrs = append(cagrs, c)
	}
	return returns, cagrs
}
