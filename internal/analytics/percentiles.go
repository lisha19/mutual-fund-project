package analytics

import "sort"

// Percentile computes the p-th percentile of xs using linear interpolation
// between the two nearest ranks (the "type 7" convention used by most
// spreadsheet tools). p is in [0,100]. xs is not modified.
func Percentile(xs []float64, p float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	if len(xs) == 1 {
		return xs[0]
	}
	sorted := append([]float64(nil), xs...)
	sort.Float64s(sorted)
	if p <= 0 {
		return sorted[0]
	}
	if p >= 100 {
		return sorted[len(sorted)-1]
	}
	rank := (p / 100) * float64(len(sorted)-1)
	lo := int(rank)
	hi := lo + 1
	if hi >= len(sorted) {
		return sorted[lo]
	}
	f := rank - float64(lo)
	return sorted[lo]*(1-f) + sorted[hi]*f
}

// MinMax returns min and max of xs.
func MinMax(xs []float64) (float64, float64) {
	if len(xs) == 0 {
		return 0, 0
	}
	lo, hi := xs[0], xs[0]
	for _, x := range xs[1:] {
		if x < lo {
			lo = x
		}
		if x > hi {
			hi = x
		}
	}
	return lo, hi
}

// Round1 rounds to 1 decimal place (matches the assignment sample).
func Round1(x float64) float64 {
	sign := 1.0
	if x < 0 {
		sign = -1
		x = -x
	}
	return sign * (float64(int(x*10+0.5)) / 10)
}
