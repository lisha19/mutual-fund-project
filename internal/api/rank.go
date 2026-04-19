package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/lisha/mutual-fund-project/internal/domain"
)

// GET /funds/rank?category=&window=&sort_by=&limit=
func (s *Server) handleRank(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	category := q.Get("category")
	if category == "" {
		writeErr(w, http.StatusUnprocessableEntity, "category required", "")
		return
	}
	win, ok := domain.ParseWindow(q.Get("window"))
	if !ok {
		writeErr(w, http.StatusUnprocessableEntity, "invalid window", "must be one of 1Y,3Y,5Y,10Y")
		return
	}
	sortBy := q.Get("sort_by")
	if sortBy == "" {
		sortBy = "median_return"
	}
	if sortBy != "median_return" && sortBy != "max_drawdown" {
		writeErr(w, http.StatusUnprocessableEntity, "invalid sort_by", "must be median_return|max_drawdown")
		return
	}
	limit := 5
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 || n > 100 {
			writeErr(w, http.StatusUnprocessableEntity, "invalid limit", "must be 1..100")
			return
		}
		limit = n
	}

	cacheKey := fmt.Sprintf("rank:%s:%s:%s:%d", category, win, sortBy, limit)
	if cached, ok := s.Cache.Get(cacheKey); ok {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Cache", "hit")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(cached)
		return
	}

	entries, total, err := s.Analytics.Rank(r.Context(), category, string(win), sortBy, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error", err.Error())
		return
	}

	yearSuffix := map[domain.Window]string{
		domain.Window1Y: "1y", domain.Window3Y: "3y", domain.Window5Y: "5y", domain.Window10Y: "10y",
	}[win]

	funds := make([]map[string]any, 0, len(entries))
	for i, e := range entries {
		row := map[string]any{
			"rank":      i + 1,
			"fund_code": e.Code,
			"fund_name": e.Name,
			"amc":       e.AMC,
		}
		if e.MedianReturn.Valid {
			row["median_return_"+yearSuffix] = e.MedianReturn.Float64
		}
		if e.MaxDrawdown.Valid {
			row["max_drawdown_"+yearSuffix] = e.MaxDrawdown.Float64
		}
		if e.LatestNAV.Valid {
			row["current_nav"] = e.LatestNAV.Float64
		}
		if e.LatestDate.Valid {
			row["last_updated"] = e.LatestDate.String
		}
		funds = append(funds, row)
	}

	body := map[string]any{
		"category":     category,
		"window":       win,
		"sorted_by":    sortBy,
		"total_funds":  total,
		"showing":      len(funds),
		"funds":        funds,
	}
	buf, _ := json.Marshal(body)
	s.Cache.Put(cacheKey, buf)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Cache", "miss")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf)
}
