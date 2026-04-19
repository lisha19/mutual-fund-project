package domain

import "time"

// Category is the normalized product-level category we track.
type Category string

const (
	CategoryMidCap   Category = "Equity: Mid Cap"
	CategorySmallCap Category = "Equity: Small Cap"
)

func AllCategories() []Category { return []Category{CategoryMidCap, CategorySmallCap} }

// Window is an analytics window (calendar years).
type Window string

const (
	Window1Y  Window = "1Y"
	Window3Y  Window = "3Y"
	Window5Y  Window = "5Y"
	Window10Y Window = "10Y"
)

func AllWindows() []Window { return []Window{Window1Y, Window3Y, Window5Y, Window10Y} }

func (w Window) Years() int {
	switch w {
	case Window1Y:
		return 1
	case Window3Y:
		return 3
	case Window5Y:
		return 5
	case Window10Y:
		return 10
	}
	return 0
}

func ParseWindow(s string) (Window, bool) {
	for _, w := range AllWindows() {
		if string(w) == s {
			return w, true
		}
	}
	return "", false
}

// Scheme is a tracked mutual fund scheme.
type Scheme struct {
	Code              string    `json:"fund_code"`
	Name              string    `json:"fund_name"`
	AMC               string    `json:"amc"`
	Category          Category  `json:"category"`
	SchemeCategoryRaw string    `json:"scheme_category_raw,omitempty"`
	CreatedAt         time.Time `json:"-"`
	UpdatedAt         time.Time `json:"-"`
}

// NAVPoint is a single daily NAV observation.
type NAVPoint struct {
	Date time.Time
	NAV  float64
}

// TrackedAMC lists the 5 AMCs in scope. Substrings are matched against scheme names
// during discovery; DisplayName is the normalized AMC name we store/return.
type TrackedAMC struct {
	DisplayName    string
	NameSubstrings []string
}

// TrackedAMCs returns the AMC-list configured per the assignment.
// Kept here (not hard-coded inside discovery) so new AMCs can be added with one edit.
func TrackedAMCs() []TrackedAMC {
	return []TrackedAMC{
		{DisplayName: "ICICI Prudential Mutual Fund", NameSubstrings: []string{"ICICI Prudential", "ICICI Pru"}},
		{DisplayName: "HDFC Mutual Fund", NameSubstrings: []string{"HDFC"}},
		{DisplayName: "Axis Mutual Fund", NameSubstrings: []string{"Axis"}},
		{DisplayName: "SBI Mutual Fund", NameSubstrings: []string{"SBI"}},
		{DisplayName: "Kotak Mahindra Mutual Fund", NameSubstrings: []string{"Kotak"}},
	}
}

// Summary statistics.
type Stats struct {
	Min    float64 `json:"min"`
	Max    float64 `json:"max"`
	Median float64 `json:"median"`
	P25    float64 `json:"p25,omitempty"`
	P75    float64 `json:"p75,omitempty"`
}

type DataAvailability struct {
	StartDate     string `json:"start_date"`
	EndDate       string `json:"end_date"`
	TotalDays     int    `json:"total_days"`
	NAVDataPoints int    `json:"nav_data_points"`
}

type AnalyticsResult struct {
	FundCode              string           `json:"fund_code"`
	FundName              string           `json:"fund_name"`
	Category              Category         `json:"category"`
	AMC                   string           `json:"amc"`
	Window                Window           `json:"window"`
	DataAvailability      DataAvailability `json:"data_availability"`
	RollingPeriodsAnalyzed int              `json:"rolling_periods_analyzed"`
	RollingReturns        *Stats           `json:"rolling_returns,omitempty"`
	MaxDrawdown           *float64         `json:"max_drawdown,omitempty"`
	CAGR                  *Stats           `json:"cagr,omitempty"`
	ComputedAt            time.Time        `json:"computed_at"`
	Status                string           `json:"status,omitempty"` // "ok" | "insufficient_history"
}
