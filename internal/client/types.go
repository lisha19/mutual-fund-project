package client

// ListEntry is one row from GET /mf (the master scheme list).
type ListEntry struct {
	SchemeCode int    `json:"schemeCode"`
	SchemeName string `json:"schemeName"`
}

// NAVResponse is the payload from GET /mf/{code}.
type NAVResponse struct {
	Meta struct {
		FundHouse      string `json:"fund_house"`
		SchemeType     string `json:"scheme_type"`
		SchemeCategory string `json:"scheme_category"`
		SchemeCode     int    `json:"scheme_code"`
		SchemeName     string `json:"scheme_name"`
	} `json:"meta"`
	Data []struct {
		Date string `json:"date"` // dd-mm-yyyy
		NAV  string `json:"nav"`
	} `json:"data"`
	Status string `json:"status"`
}
