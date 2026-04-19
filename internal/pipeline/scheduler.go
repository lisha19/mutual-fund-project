package pipeline

import (
	"context"

	"github.com/robfig/cron/v3"
	"github.com/rs/zerolog/log"
)

// Scheduler wraps robfig/cron to run incremental syncs on a fixed schedule.
type Scheduler struct {
	cron     *cron.Cron
	pipeline *Pipeline
}

func NewScheduler(p *Pipeline) *Scheduler {
	return &Scheduler{
		cron:     cron.New(),
		pipeline: p,
	}
}

// Start registers the cron entry and begins the scheduler. Blocks until ctx is
// cancelled, at which point it drains gracefully.
func (s *Scheduler) Start(ctx context.Context, spec string) error {
	_, err := s.cron.AddFunc(spec, func() {
		log.Info().Str("component", "scheduler").Msg("scheduler.tick")
		if _, _, err := s.pipeline.Run(ctx, KindIncremental); err != nil {
			log.Warn().Err(err).Msg("scheduler.run_failed")
		}
	})
	if err != nil {
		return err
	}
	s.cron.Start()
	go func() {
		<-ctx.Done()
		<-s.cron.Stop().Done()
	}()
	return nil
}
