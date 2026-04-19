package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/lisha/mutual-fund-project/internal/domain"
)

// GET /funds/{code}/analytics?window=1Y|3Y|5Y|10Y
func (s *Server) handleAnalytics(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")
	windowStr := r.URL.Query().Get("window")
	win, ok := domain.ParseWindow(windowStr)
	if !ok {
		writeErr(w, http.StatusUnprocessableEntity, "invalid window", "must be one of 1Y,3Y,5Y,10Y")
		return
	}

	cacheKey := "analytics:" + code + ":" + string(win)
	if cached, ok := s.Cache.Get(cacheKey); ok {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Cache", "hit")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(cached)
		return
	}

	// Verify fund exists (so we return 404 instead of 503 for unknown codes).
	if _, err := s.Schemes.Get(r.Context(), code); err != nil {
		writeErr(w, http.StatusNotFound, "fund not found", "")
		return
	}

	payload, ok, err := s.Analytics.GetPayload(r.Context(), code, string(win))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error", err.Error())
		return
	}
	if !ok {
		w.Header().Set("Retry-After", "60")
		writeErr(w, http.StatusServiceUnavailable, "analytics not yet computed", "run /sync/trigger or wait for daily cron")
		return
	}
	s.Cache.Put(cacheKey, []byte(payload))
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Cache", "miss")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(payload))
}
