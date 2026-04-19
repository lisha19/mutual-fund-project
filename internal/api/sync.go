package api

import (
	"net/http"
	"time"

	"github.com/lisha/mutual-fund-project/internal/pipeline"
)

// POST /sync/trigger — kicks off an incremental sync if one is not already running.
func (s *Server) handleSyncTrigger(w http.ResponseWriter, r *http.Request) {
	if s.Pipeline.IsRunning() {
		writeJSON(w, http.StatusAccepted, map[string]any{
			"status":  "already_running",
			"message": "a sync is in progress; skipped",
		})
		return
	}
	// Run in background; respond immediately so the client isn't blocked.
	go func() {
		ctx, cancel := withTimeoutSafe(10 * time.Minute)
		defer cancel()
		_, _, _ = s.Pipeline.Run(ctx, pipeline.KindIncremental)
		s.Cache.Invalidate()
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{
		"status":  "triggered",
		"started_at": time.Now().UTC().Format(time.RFC3339),
	})
}

// GET /sync/status — returns latest run + per-scheme sync state + rate-limiter usage.
func (s *Server) handleSyncStatus(w http.ResponseWriter, r *http.Request) {
	latest, err := s.SyncRepo.LatestRun(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error", err.Error())
		return
	}
	states, err := s.SyncRepo.ListAll(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error", err.Error())
		return
	}
	rl := s.Limiter.Snapshot()

	body := map[string]any{
		"running": s.Pipeline.IsRunning(),
		"rate_limiter": map[string]any{
			"last_1s": rl.Last1s,
			"last_1m": rl.Last1m,
			"last_1h": rl.Last1h,
			"limits": map[string]int{
				"per_second": rl.Limits.PerSecond,
				"per_minute": rl.Limits.PerMinute,
				"per_hour":   rl.Limits.PerHour,
			},
		},
	}
	if latest != nil {
		body["latest_run"] = map[string]any{
			"id":             latest.ID,
			"kind":           latest.Kind,
			"status":         latest.Status,
			"started_at":     latest.StartedAt,
			"finished_at":    nullable(latest.FinishedAt),
			"schemes_done":   latest.SchemesDone,
			"schemes_failed": latest.SchemesFailed,
			"message":        nullableString(latest.Message),
		}
	}
	perScheme := make([]map[string]any, 0, len(states))
	for _, st := range states {
		perScheme = append(perScheme, map[string]any{
			"code":          st.Code,
			"status":        st.Status,
			"last_nav_date": nullableString(st.LastNAVDate),
			"last_sync_at":  nullable(st.LastSyncAt),
			"attempts":      st.Attempts,
			"error":         nullableString(st.Error),
		})
	}
	body["schemes"] = perScheme
	writeJSON(w, http.StatusOK, body)
}
