// Package api wires the HTTP router and handlers.
package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/lisha/mutual-fund-project/internal/analytics"
	"github.com/lisha/mutual-fund-project/internal/cache"
	"github.com/lisha/mutual-fund-project/internal/pipeline"
	"github.com/lisha/mutual-fund-project/internal/ratelimit"
	"github.com/lisha/mutual-fund-project/internal/storage"
)

type Server struct {
	Schemes   *storage.SchemesRepo
	NAV       *storage.NAVRepo
	Analytics *storage.AnalyticsRepo
	SyncRepo  *storage.SyncRepo
	Engine    *analytics.Engine
	Pipeline  *pipeline.Pipeline
	Limiter   *ratelimit.Limiter
	Cache     *cache.LRU
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(recoverer)
	r.Use(accessLog)

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	r.Route("/funds", func(r chi.Router) {
		r.Get("/", s.handleListFunds)
		r.Get("/rank", s.handleRank)
		r.Get("/{code}", s.handleGetFund)
		r.Get("/{code}/analytics", s.handleAnalytics)
	})

	r.Route("/sync", func(r chi.Router) {
		r.Post("/trigger", s.handleSyncTrigger)
		r.Get("/status", s.handleSyncStatus)
	})

	return r
}
