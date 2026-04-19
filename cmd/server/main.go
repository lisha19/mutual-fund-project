package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/lisha/mutual-fund-project/internal/analytics"
	"github.com/lisha/mutual-fund-project/internal/api"
	"github.com/lisha/mutual-fund-project/internal/cache"
	"github.com/lisha/mutual-fund-project/internal/client"
	"github.com/lisha/mutual-fund-project/internal/config"
	"github.com/lisha/mutual-fund-project/internal/discovery"
	"github.com/lisha/mutual-fund-project/internal/pipeline"
	"github.com/lisha/mutual-fund-project/internal/ratelimit"
	"github.com/lisha/mutual-fund-project/internal/storage"
)

func main() {
	cfg := config.Load()
	configureLogger(cfg.LogLevel)

	if err := run(cfg); err != nil {
		log.Fatal().Err(err).Msg("fatal")
	}
}

func run(cfg config.Config) error {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	db, err := storage.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	log.Info().Str("path", cfg.DBPath).Msg("sqlite.opened")

	schemesRepo := storage.NewSchemesRepo(db)
	navRepo := storage.NewNAVRepo(db)
	analyticsRepo := storage.NewAnalyticsRepo(db)
	syncRepo := storage.NewSyncRepo(db)

	rlStore := ratelimit.NewSQLStore(db)
	limiter, err := ratelimit.New(ctx, rlStore, ratelimit.Limits{
		PerSecond: cfg.RLPerSecond,
		PerMinute: cfg.RLPerMinute,
		PerHour:   cfg.RLPerHour,
	})
	if err != nil {
		return err
	}
	go limiter.JanitorLoop(ctx, 5*time.Minute)

	mfClient := client.New(cfg.MFAPIBaseURL, limiter)
	engine := analytics.NewEngine(schemesRepo, navRepo, analyticsRepo)
	pipe := pipeline.New(mfClient, schemesRepo, navRepo, syncRepo, engine)

	// One-time discovery on every startup (idempotent; cheap given rate limiter).
	// Run in background so the HTTP server comes up immediately.
	go func() {
		disc := discovery.New(mfClient, schemesRepo)
		if err := disc.Run(ctx); err != nil {
			log.Warn().Err(err).Msg("discovery.failed")
		}
		// Kick off a run if anything is missing/stale.
		if _, _, err := pipe.Run(ctx, pipeline.KindBackfill); err != nil {
			log.Warn().Err(err).Msg("startup.backfill_failed")
		}
	}()

	scheduler := pipeline.NewScheduler(pipe)
	if err := scheduler.Start(ctx, cfg.SyncCron); err != nil {
		return err
	}

	lru := cache.New(256)
	srv := &api.Server{
		Schemes:   schemesRepo,
		NAV:       navRepo,
		Analytics: analyticsRepo,
		SyncRepo:  syncRepo,
		Engine:    engine,
		Pipeline:  pipe,
		Limiter:   limiter,
		Cache:     lru,
	}

	httpSrv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           srv.Router(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		log.Info().Str("addr", cfg.HTTPAddr).Msg("http.listening")
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	select {
	case <-ctx.Done():
		log.Info().Msg("shutdown.signal")
	case err := <-serverErr:
		log.Error().Err(err).Msg("http.fatal")
		return err
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	return httpSrv.Shutdown(shutdownCtx)
}

func configureLogger(level string) {
	zerolog.TimeFieldFormat = time.RFC3339
	lvl, err := zerolog.ParseLevel(strings.ToLower(level))
	if err != nil {
		lvl = zerolog.InfoLevel
	}
	zerolog.SetGlobalLevel(lvl)
	log.Logger = zerolog.New(os.Stdout).With().Timestamp().Logger()
}
