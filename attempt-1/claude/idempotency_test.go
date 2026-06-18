package payment

import (
	"context"
	"sync"
	"testing"
	"time"
)

// testClock is a deterministic, concurrency-safe time source for tests.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func newTestClock() *testClock {
	return &testClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func TestMemoryStoreClaimLifecycle(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()

	rec, claimed, err := s.Begin(ctx, "k")
	if err != nil || !claimed {
		t.Fatalf("first Begin = (%+v, %v, %v), want claimed", rec, claimed, err)
	}
	if rec.Status != StatusInProgress {
		t.Fatalf("claim status = %v, want StatusInProgress", rec.Status)
	}

	// A second Begin while in progress must not grant the claim.
	if _, claimed, _ := s.Begin(ctx, "k"); claimed {
		t.Fatal("second Begin granted a concurrent claim")
	}

	// After a terminal outcome, Begin replays it rather than re-claiming.
	if err := s.Finish(ctx, "k", Record{Status: StatusSucceeded, ChargeRef: "ch_1"}); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	rec, claimed, _ = s.Begin(ctx, "k")
	if claimed {
		t.Fatal("Begin re-claimed a terminal key")
	}
	if rec.Status != StatusSucceeded || rec.ChargeRef != "ch_1" {
		t.Fatalf("replayed record = %+v, want succeeded ch_1", rec)
	}
}

func TestMemoryStoreReleaseAllowsRetry(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()

	if _, claimed, _ := s.Begin(ctx, "k"); !claimed {
		t.Fatal("Begin did not claim")
	}
	if err := s.Release(ctx, "k"); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if _, claimed, _ := s.Begin(ctx, "k"); !claimed {
		t.Fatal("Begin after Release did not re-claim")
	}
}

func TestMemoryStoreStaleClaimRecovery(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	s := NewMemoryStore(withClock(clock.now), WithClaimTTL(time.Minute))

	if _, claimed, _ := s.Begin(ctx, "k"); !claimed {
		t.Fatal("Begin did not claim")
	}

	// Still within the TTL: the claim is honoured.
	clock.advance(30 * time.Second)
	if _, claimed, _ := s.Begin(ctx, "k"); claimed {
		t.Fatal("claim recovered before TTL elapsed")
	}

	// Past the TTL: the stale claim may be recovered.
	clock.advance(time.Minute)
	if _, claimed, _ := s.Begin(ctx, "k"); !claimed {
		t.Fatal("stale claim was not recovered after TTL")
	}
}

func TestMemoryStoreTTLDisabled(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock()
	s := NewMemoryStore(withClock(clock.now), WithClaimTTL(0))

	if _, claimed, _ := s.Begin(ctx, "k"); !claimed {
		t.Fatal("Begin did not claim")
	}
	clock.advance(24 * time.Hour)
	if _, claimed, _ := s.Begin(ctx, "k"); claimed {
		t.Fatal("claim recovered with TTL disabled")
	}
}

func TestMemoryStoreConcurrentBeginGrantsOnce(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()

	const n = 64
	var wg sync.WaitGroup
	var granted int64
	var mu sync.Mutex

	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			if _, claimed, _ := s.Begin(ctx, "k"); claimed {
				mu.Lock()
				granted++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if granted != 1 {
		t.Fatalf("claim granted %d times, want exactly 1", granted)
	}
}
