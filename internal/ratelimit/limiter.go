// Package ratelimit implements a sliding-window-log rate limiter that enforces
// three simultaneous limits (per-second, per-minute, per-hour) and persists its
// event log to SQLite so the budget survives restarts.
//
// Correctness sketch:
//
//	Hold m. Let E = {ts of persisted events within last hour}. For each window
//	W in {1s, 60s, 3600s} with limit L(W), Wait() returns only when
//	|{e in E : now-W < e <= now}| < L(W) for every W, and atomically appends now.
//	Because the check-and-append is covered by m, no interleaving can put us
//	over-limit at the instant of append; and because every past append is still
//	in E (trimmed only when older than any window), all future checks see the
//	correct state.
package ratelimit

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

type Limits struct {
	PerSecond int
	PerMinute int
	PerHour   int
}

type Store interface {
	LoadSince(ctx context.Context, sinceMs int64) ([]int64, error)
	Insert(ctx context.Context, tsMs int64) error
	PurgeBefore(ctx context.Context, beforeMs int64) error
}

type Limiter struct {
	limits Limits
	store  Store
	logger zerolog.Logger

	mu     sync.Mutex
	events []int64 // unix-ms, ascending order
	now    func() time.Time
}

// New creates a Limiter, hydrating its in-memory ring from the store.
func New(ctx context.Context, store Store, limits Limits) (*Limiter, error) {
	l := &Limiter{
		limits: limits,
		store:  store,
		logger: log.With().Str("component", "ratelimit").Logger(),
		now:    time.Now,
	}
	nowMs := time.Now().UnixMilli()
	events, err := store.LoadSince(ctx, nowMs-int64(time.Hour/time.Millisecond))
	if err != nil {
		return nil, err
	}
	sort.Slice(events, func(i, j int) bool { return events[i] < events[j] })
	l.events = events
	return l, nil
}

// Wait blocks until a request slot is available and then persistently records it.
// It returns ctx.Err() if the context is cancelled.
func (l *Limiter) Wait(ctx context.Context) error {
	for {
		l.mu.Lock()
		nowMs := l.now().UnixMilli()
		l.trimLocked(nowMs)

		c1s := l.countWithinLocked(nowMs, 1_000)
		c1m := l.countWithinLocked(nowMs, 60_000)
		c1h := len(l.events)

		if c1s < l.limits.PerSecond && c1m < l.limits.PerMinute && c1h < l.limits.PerHour {
			l.events = append(l.events, nowMs)
			l.mu.Unlock()
			if err := l.store.Insert(ctx, nowMs); err != nil {
				// Roll back the in-memory append so the two stay consistent.
				l.mu.Lock()
				l.events = l.events[:len(l.events)-1]
				l.mu.Unlock()
				return err
			}
			l.logger.Info().
				Int64("ts", nowMs).
				Int("c1s", c1s+1).
				Int("c1m", c1m+1).
				Int("c1h", c1h+1).
				Msg("rl.acquired")
			return nil
		}

		wait := l.waitDurationLocked(nowMs, c1s, c1m, c1h)
		l.mu.Unlock()

		if wait <= 0 {
			wait = 10 * time.Millisecond
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// trimLocked drops events older than 1 hour from the in-memory ring.
func (l *Limiter) trimLocked(nowMs int64) {
	cutoff := nowMs - 3_600_000
	i := sort.Search(len(l.events), func(i int) bool { return l.events[i] > cutoff })
	if i > 0 {
		l.events = append(l.events[:0], l.events[i:]...)
	}
}

// countWithinLocked returns the number of events in (nowMs-windowMs, nowMs].
func (l *Limiter) countWithinLocked(nowMs, windowMs int64) int {
	cutoff := nowMs - windowMs
	i := sort.Search(len(l.events), func(i int) bool { return l.events[i] > cutoff })
	return len(l.events) - i
}

// waitDurationLocked computes the shortest time to sleep such that at least one
// window frees up a slot.
func (l *Limiter) waitDurationLocked(nowMs int64, c1s, c1m, c1h int) time.Duration {
	waits := []int64{}
	if c1s >= l.limits.PerSecond {
		// The oldest event within the 1s window exits at events[len-L(1s)] + 1000ms.
		idx := len(l.events) - l.limits.PerSecond
		if idx >= 0 {
			waits = append(waits, l.events[idx]+1_000-nowMs)
		}
	}
	if c1m >= l.limits.PerMinute {
		idx := len(l.events) - l.limits.PerMinute
		if idx >= 0 {
			waits = append(waits, l.events[idx]+60_000-nowMs)
		}
	}
	if c1h >= l.limits.PerHour {
		idx := len(l.events) - l.limits.PerHour
		if idx >= 0 {
			waits = append(waits, l.events[idx]+3_600_000-nowMs)
		}
	}
	if len(waits) == 0 {
		return 0
	}
	minW := waits[0]
	for _, w := range waits[1:] {
		if w < minW {
			minW = w
		}
	}
	return time.Duration(minW) * time.Millisecond
}

// JanitorLoop periodically purges persisted events older than 1 hour.
// Blocks until ctx is cancelled.
func (l *Limiter) JanitorLoop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			cutoff := time.Now().Add(-time.Hour).UnixMilli()
			if err := l.store.PurgeBefore(ctx, cutoff); err != nil {
				l.logger.Warn().Err(err).Msg("rl.purge_failed")
			}
		}
	}
}

// Snapshot returns per-window usage counts (for /sync/status and tests).
type Snapshot struct {
	Last1s int
	Last1m int
	Last1h int
	Limits Limits
}

func (l *Limiter) Snapshot() Snapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	nowMs := l.now().UnixMilli()
	l.trimLocked(nowMs)
	return Snapshot{
		Last1s: l.countWithinLocked(nowMs, 1_000),
		Last1m: l.countWithinLocked(nowMs, 60_000),
		Last1h: len(l.events),
		Limits: l.limits,
	}
}
