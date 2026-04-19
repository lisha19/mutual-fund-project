package ratelimit

import (
	"context"
	"sort"
	"sync"
	"testing"
	"time"
)

// memStore is an in-memory Store for tests.
type memStore struct {
	mu     sync.Mutex
	events []int64
}

func (m *memStore) LoadSince(ctx context.Context, sinceMs int64) ([]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []int64{}
	for _, e := range m.events {
		if e > sinceMs {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}
func (m *memStore) Insert(ctx context.Context, tsMs int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, tsMs)
	return nil
}
func (m *memStore) PurgeBefore(ctx context.Context, beforeMs int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.events[:0]
	for _, e := range m.events {
		if e > beforeMs {
			out = append(out, e)
		}
	}
	m.events = out
	return nil
}

func newTestLimiter(t *testing.T, limits Limits) (*Limiter, *memStore) {
	t.Helper()
	s := &memStore{}
	l, err := New(context.Background(), s, limits)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	return l, s
}

// verifyInvariants ensures no window ever contains more events than its limit.
// Uses a small tolerance (1 slot) since Wait's check-then-append is atomic but
// the timestamps stamped inside Wait are wall-clock; a verifier using wall-clock
// boundaries has to allow for ~1ms boundary drift. We use exact stamped
// timestamps so the check is strict.
func verifyInvariants(t *testing.T, stamps []int64, limits Limits) {
	t.Helper()
	sort.Slice(stamps, func(i, j int) bool { return stamps[i] < stamps[j] })
	check := func(windowMs int64, limit int, label string) {
		// For each event, count how many of the previous events (including self)
		// fall within windowMs.
		for i, ts := range stamps {
			cnt := 1
			for j := i - 1; j >= 0; j-- {
				if ts-stamps[j] < windowMs {
					cnt++
				} else {
					break
				}
			}
			if cnt > limit {
				t.Fatalf("%s violated at idx %d: %d stamps in %dms window (limit %d)", label, i, cnt, windowMs, limit)
			}
		}
	}
	check(1_000, limits.PerSecond, "per-second")
	check(60_000, limits.PerMinute, "per-minute")
	check(3_600_000, limits.PerHour, "per-hour")
}

func TestPerSecondLimit(t *testing.T) {
	l, _ := newTestLimiter(t, Limits{PerSecond: 2, PerMinute: 1000, PerHour: 10000})
	ctx := context.Background()
	start := time.Now()
	N := 6
	for i := 0; i < N; i++ {
		if err := l.Wait(ctx); err != nil {
			t.Fatalf("wait: %v", err)
		}
	}
	elapsed := time.Since(start)
	// With 2/s, N requests need at least (N-2)/2 seconds.
	minExpected := time.Duration((N-2)/2) * time.Second
	if elapsed+50*time.Millisecond < minExpected {
		t.Fatalf("elapsed %v < minExpected %v", elapsed, minExpected)
	}
	verifyInvariants(t, l.events, l.limits)
}

func TestAllThreeLimitsEnforced(t *testing.T) {
	l, _ := newTestLimiter(t, Limits{PerSecond: 2, PerMinute: 5, PerHour: 100})
	ctx := context.Background()
	N := 6
	for i := 0; i < N; i++ {
		if err := l.Wait(ctx); err != nil {
			t.Fatalf("wait: %v", err)
		}
	}
	verifyInvariants(t, l.events, l.limits)
}

func TestConcurrentAccess(t *testing.T) {
	l, _ := newTestLimiter(t, Limits{PerSecond: 2, PerMinute: 1000, PerHour: 10000})
	ctx := context.Background()
	var wg sync.WaitGroup
	goroutines := 10
	perG := 3
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < perG; j++ {
				if err := l.Wait(ctx); err != nil {
					t.Errorf("wait: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if got := len(l.events); got != goroutines*perG {
		t.Fatalf("want %d events, got %d", goroutines*perG, got)
	}
	verifyInvariants(t, l.events, l.limits)
}

func TestPersistenceAcrossRestart(t *testing.T) {
	store := &memStore{}
	l1, err := New(context.Background(), store, Limits{PerSecond: 2, PerMinute: 50, PerHour: 5})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		if err := l1.Wait(ctx); err != nil {
			t.Fatalf("wait: %v", err)
		}
	}
	// All 5 events are within the same ~few-ms and should be in the store.
	if len(store.events) != 5 {
		t.Fatalf("store has %d events, want 5", len(store.events))
	}
	// New limiter hydrates from store; the hour budget is already exhausted.
	l2, err := New(ctx, store, Limits{PerSecond: 2, PerMinute: 50, PerHour: 5})
	if err != nil {
		t.Fatal(err)
	}
	snap := l2.Snapshot()
	if snap.Last1h != 5 {
		t.Fatalf("after restart, Last1h=%d, want 5", snap.Last1h)
	}
	// A Wait should now block — verify with a short ctx timeout.
	ctxShort, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if err := l2.Wait(ctxShort); err == nil {
		t.Fatal("expected wait to block (hour budget exhausted)")
	}
}

func TestPerHourLimitWithSeededHistory(t *testing.T) {
	store := &memStore{}
	now := time.Now().UnixMilli()
	// Seed 299 events spread over the last ~3500s (all inside the hour window).
	for i := 0; i < 299; i++ {
		store.events = append(store.events, now-int64(3_500_000)+int64(i)*10_000)
	}
	l, err := New(context.Background(), store, Limits{PerSecond: 2, PerMinute: 50, PerHour: 300})
	if err != nil {
		t.Fatal(err)
	}
	// One slot is still free — Wait returns immediately.
	ctxFast, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if err := l.Wait(ctxFast); err != nil {
		t.Fatalf("first wait: %v", err)
	}
	// Second one should block until the oldest seeded event exits the hour window.
	ctxShort, cancel2 := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel2()
	if err := l.Wait(ctxShort); err == nil {
		t.Fatal("expected second wait to block (hour budget full)")
	}
}
