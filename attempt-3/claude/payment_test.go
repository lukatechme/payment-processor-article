package payment

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// countingProcessor is a core processor that counts how many times it is called
// and runs a programmable behaviour function for each call.
type countingProcessor struct {
	calls    atomic.Int64
	behave   func(call int64, p Payment) error
	lastSeen atomic.Int64
}

func (c *countingProcessor) Process(_ context.Context, p Payment) error {
	n := c.calls.Add(1)
	c.lastSeen.Store(p.AmountCents)
	if c.behave == nil {
		return nil
	}
	return c.behave(n, p)
}

func okPayment() Payment { return Payment{ID: "p-1", AmountCents: 4200} }

// --- Requirement 1: validation ---------------------------------------------

func TestValidation_RejectsNonPositiveAmount(t *testing.T) {
	for _, amount := range []int64{0, -1, -9999} {
		t.Run(fmt.Sprintf("amount=%d", amount), func(t *testing.T) {
			core := &countingProcessor{}
			p := New(core, WithValidation())

			err := p.Process(context.Background(), Payment{ID: "p-1", AmountCents: amount})
			if !errors.Is(err, ErrInvalidAmount) {
				t.Fatalf("want ErrInvalidAmount, got %v", err)
			}
			if got := core.calls.Load(); got != 0 {
				t.Fatalf("core must not be called for invalid amount, got %d calls", got)
			}
		})
	}
}

func TestValidation_RejectsEmptyID(t *testing.T) {
	core := &countingProcessor{}
	p := New(core, WithValidation())

	err := p.Process(context.Background(), Payment{ID: "", AmountCents: 100})
	if !errors.Is(err, ErrEmptyID) {
		t.Fatalf("want ErrEmptyID, got %v", err)
	}
	if got := core.calls.Load(); got != 0 {
		t.Fatalf("core must not be called, got %d calls", got)
	}
}

func TestValidation_AllowsPositiveAmount(t *testing.T) {
	core := &countingProcessor{}
	p := New(core, WithValidation())

	if err := p.Process(context.Background(), okPayment()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := core.calls.Load(); got != 1 {
		t.Fatalf("want 1 core call, got %d", got)
	}
}

// --- Requirement 2: duplicate protection -----------------------------------

func TestDedup_SecondCallDoesNotReachCore(t *testing.T) {
	core := &countingProcessor{}
	p := New(core, WithDedup(NewMemoryStore()))

	if err := p.Process(context.Background(), okPayment()); err != nil {
		t.Fatalf("first call: unexpected error: %v", err)
	}

	err := p.Process(context.Background(), okPayment())
	if !errors.Is(err, ErrAlreadyProcessed) {
		t.Fatalf("second call: want ErrAlreadyProcessed, got %v", err)
	}
	if got := core.calls.Load(); got != 1 {
		t.Fatalf("core must be called exactly once, got %d", got)
	}
}

func TestDedup_FailedPaymentIsNotMarked(t *testing.T) {
	boom := errors.New("permanent failure")
	core := &countingProcessor{behave: func(call int64, _ Payment) error {
		if call == 1 {
			return boom // first attempt fails permanently
		}
		return nil // a later resubmission succeeds
	}}
	p := New(core, WithDedup(NewMemoryStore()))

	if err := p.Process(context.Background(), okPayment()); !errors.Is(err, boom) {
		t.Fatalf("first call: want boom, got %v", err)
	}
	// Because the first call failed, the ID must NOT be marked processed, so a
	// resubmission is allowed to reach the core again.
	if err := p.Process(context.Background(), okPayment()); err != nil {
		t.Fatalf("resubmission: unexpected error: %v", err)
	}
	if got := core.calls.Load(); got != 2 {
		t.Fatalf("want 2 core calls, got %d", got)
	}
}

func TestDedup_DifferentIDsAreIndependent(t *testing.T) {
	core := &countingProcessor{}
	p := New(core, WithDedup(NewMemoryStore()))

	for _, id := range []string{"a", "b", "c"} {
		if err := p.Process(context.Background(), Payment{ID: id, AmountCents: 1}); err != nil {
			t.Fatalf("id %s: unexpected error: %v", id, err)
		}
	}
	if got := core.calls.Load(); got != 3 {
		t.Fatalf("want 3 core calls, got %d", got)
	}
}

func TestDedup_ConcurrentSameIDProcessedOnce(t *testing.T) {
	const goroutines = 50
	core := &countingProcessor{behave: func(_ int64, _ Payment) error {
		time.Sleep(time.Millisecond) // widen the check-then-act window
		return nil
	}}
	p := New(core, WithDedup(NewMemoryStore()))

	var (
		wg          sync.WaitGroup
		successes   atomic.Int64
		duplicates  atomic.Int64
		otherErrors atomic.Int64
	)
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch err := p.Process(context.Background(), okPayment()); {
			case err == nil:
				successes.Add(1)
			case errors.Is(err, ErrAlreadyProcessed):
				duplicates.Add(1)
			default:
				otherErrors.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := core.calls.Load(); got != 1 {
		t.Fatalf("core must run exactly once under concurrency, got %d", got)
	}
	if successes.Load() != 1 {
		t.Fatalf("want exactly 1 success, got %d", successes.Load())
	}
	if duplicates.Load() != goroutines-1 {
		t.Fatalf("want %d duplicate errors, got %d", goroutines-1, duplicates.Load())
	}
	if otherErrors.Load() != 0 {
		t.Fatalf("unexpected non-duplicate errors: %d", otherErrors.Load())
	}
}

// --- Requirement 3: retry on temporary failures ----------------------------

func TestRetry_RetriesTemporaryThenSucceeds(t *testing.T) {
	core := &countingProcessor{behave: func(call int64, _ Payment) error {
		if call < 3 {
			return Temporary(errors.New("flaky"))
		}
		return nil // succeeds on the 3rd attempt
	}}
	p := New(core, WithRetry(3, NoBackoff))

	if err := p.Process(context.Background(), okPayment()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := core.calls.Load(); got != 3 {
		t.Fatalf("want 3 attempts, got %d", got)
	}
}

func TestRetry_StopsImmediatelyOnSuccess(t *testing.T) {
	core := &countingProcessor{} // succeeds on first call
	p := New(core, WithRetry(3, NoBackoff))

	if err := p.Process(context.Background(), okPayment()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := core.calls.Load(); got != 1 {
		t.Fatalf("want 1 attempt, got %d", got)
	}
}

func TestRetry_DoesNotRetryPermanentError(t *testing.T) {
	permanent := errors.New("declined")
	core := &countingProcessor{behave: func(int64, Payment) error { return permanent }}
	p := New(core, WithRetry(3, NoBackoff))

	err := p.Process(context.Background(), okPayment())
	if !errors.Is(err, permanent) {
		t.Fatalf("want permanent error, got %v", err)
	}
	if got := core.calls.Load(); got != 1 {
		t.Fatalf("permanent error must not be retried, got %d attempts", got)
	}
}

func TestRetry_ReturnsFinalErrorAfterExhaustion(t *testing.T) {
	final := errors.New("still flaky")
	core := &countingProcessor{behave: func(int64, Payment) error { return Temporary(final) }}
	p := New(core, WithRetry(3, NoBackoff))

	err := p.Process(context.Background(), okPayment())
	if !errors.Is(err, final) {
		t.Fatalf("want final wrapped error, got %v", err)
	}
	if got := core.calls.Load(); got != 3 {
		t.Fatalf("want 3 attempts, got %d", got)
	}
}

func TestRetry_SentinelTemporaryIsRetried(t *testing.T) {
	core := &countingProcessor{behave: func(call int64, _ Payment) error {
		if call < 2 {
			return fmt.Errorf("gateway hiccup: %w", ErrTemporary)
		}
		return nil
	}}
	p := New(core, WithRetry(3, NoBackoff))

	if err := p.Process(context.Background(), okPayment()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := core.calls.Load(); got != 2 {
		t.Fatalf("want 2 attempts, got %d", got)
	}
}

func TestRetry_DefaultsToThreeAttempts(t *testing.T) {
	core := &countingProcessor{behave: func(int64, Payment) error { return Temporary(errors.New("x")) }}
	p := New(core, WithRetry(0, NoBackoff)) // 0 -> DefaultMaxAttempts

	_ = p.Process(context.Background(), okPayment())
	if got := core.calls.Load(); got != DefaultMaxAttempts {
		t.Fatalf("want %d attempts, got %d", DefaultMaxAttempts, got)
	}
}

// --- Requirement 4: audit log ----------------------------------------------

func TestAudit_RecordsEveryAttempt(t *testing.T) {
	core := &countingProcessor{behave: func(call int64, _ Payment) error {
		if call < 3 {
			return Temporary(errors.New("flaky"))
		}
		return nil
	}}
	log := NewMemoryAuditLog()
	p := New(core, WithRetry(3, NoBackoff), WithAudit(log))

	if err := p.Process(context.Background(), okPayment()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	entries := log.Entries()
	if len(entries) != 3 {
		t.Fatalf("want 3 audit entries, got %d", len(entries))
	}
	for i, e := range entries {
		wantAttempt := i + 1
		if e.Attempt != wantAttempt {
			t.Errorf("entry %d: want attempt %d, got %d", i, wantAttempt, e.Attempt)
		}
		if e.PaymentID != "p-1" {
			t.Errorf("entry %d: want payment id p-1, got %q", i, e.PaymentID)
		}
		lastAttempt := i == len(entries)-1
		if e.Success != lastAttempt {
			t.Errorf("entry %d: want success=%v, got %v", i, lastAttempt, e.Success)
		}
		if lastAttempt && e.Err != nil {
			t.Errorf("entry %d: success entry must have nil err, got %v", i, e.Err)
		}
		if !lastAttempt && e.Err == nil {
			t.Errorf("entry %d: failed entry must carry an error", i)
		}
	}
}

func TestAudit_RecordsSingleAttemptWhenRetryDisabled(t *testing.T) {
	core := &countingProcessor{}
	log := NewMemoryAuditLog()
	p := New(core, WithAudit(log))

	if err := p.Process(context.Background(), okPayment()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	entries := log.Entries()
	if len(entries) != 1 {
		t.Fatalf("want 1 entry, got %d", len(entries))
	}
	if entries[0].Attempt != 1 || !entries[0].Success {
		t.Fatalf("want attempt=1 success=true, got attempt=%d success=%v", entries[0].Attempt, entries[0].Success)
	}
}

// --- Requirement 5: independent, reorderable features ----------------------

func TestFeatures_CanBeEnabledIndependently(t *testing.T) {
	// Only validation: invalid amount rejected, but duplicates are NOT caught.
	core := &countingProcessor{}
	p := New(core, WithValidation())

	if err := p.Process(context.Background(), okPayment()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := p.Process(context.Background(), okPayment()); err != nil {
		t.Fatalf("dedup is disabled, second call should succeed, got %v", err)
	}
	if got := core.calls.Load(); got != 2 {
		t.Fatalf("want 2 core calls (no dedup), got %d", got)
	}
}

func TestFeatures_BareCoreIsUnchanged(t *testing.T) {
	// With no options, New returns a processor that behaves exactly like core.
	core := &countingProcessor{}
	p := New(core)

	// Even an "invalid" amount reaches core, because validation is disabled.
	if err := p.Process(context.Background(), Payment{ID: "x", AmountCents: -5}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := core.calls.Load(); got != 1 {
		t.Fatalf("want 1 core call, got %d", got)
	}
}

func TestFeatures_ReorderableViaChain(t *testing.T) {
	// Demonstrate that the same core can be composed in a custom order using the
	// low-level Chain primitive, without modifying the core operation.
	core := &countingProcessor{behave: func(call int64, _ Payment) error {
		if call < 2 {
			return Temporary(errors.New("flaky"))
		}
		return nil
	}}
	log := NewMemoryAuditLog()

	// audit OUTSIDE retry: a single entry for the overall outcome.
	p := Chain(core,
		Validate,
		Audit(log),
		Retry(3, NoBackoff),
	)
	if err := p.Process(context.Background(), okPayment()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := core.calls.Load(); got != 2 {
		t.Fatalf("want 2 core calls, got %d", got)
	}
	if entries := log.Entries(); len(entries) != 1 {
		t.Fatalf("audit outside retry should record 1 entry, got %d", len(entries))
	}
}

// --- Requirement 6: context support ----------------------------------------

func TestContext_CancelledBeforeProcessing(t *testing.T) {
	core := &countingProcessor{}
	p := New(core, WithValidation(), WithDedup(NewMemoryStore()), WithRetry(3, NoBackoff), WithAudit(NewMemoryAuditLog()))

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel up front

	err := p.Process(ctx, okPayment())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if got := core.calls.Load(); got != 0 {
		t.Fatalf("core must not run on cancelled context, got %d", got)
	}
}

func TestContext_CancelledBetweenRetries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	core := &countingProcessor{behave: func(_ int64, _ Payment) error {
		cancel() // cancel during the first attempt
		return Temporary(errors.New("flaky"))
	}}
	p := New(core, WithRetry(3, ConstantBackoff(time.Hour))) // long backoff so cancel wins

	start := time.Now()
	err := p.Process(ctx, okPayment())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if got := core.calls.Load(); got != 1 {
		t.Fatalf("want exactly 1 attempt before cancel, got %d", got)
	}
	if elapsed := time.Since(start); elapsed > time.Minute {
		t.Fatalf("cancel should abort the backoff wait promptly, waited %v", elapsed)
	}
}

func TestContext_DeadlineRespectedDuringBackoff(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	core := &countingProcessor{behave: func(int64, Payment) error { return Temporary(errors.New("flaky")) }}
	p := New(core, WithRetry(3, ConstantBackoff(time.Hour)))

	err := p.Process(ctx, okPayment())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want context.DeadlineExceeded, got %v", err)
	}
}

// --- temporary error helpers -----------------------------------------------

func TestIsTemporary(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"plain", errors.New("x"), false},
		{"wrapped temporary", Temporary(errors.New("x")), true},
		{"sentinel", fmt.Errorf("y: %w", ErrTemporary), true},
		{"wrapped temporary preserves Is", Temporary(ErrInvalidAmount), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsTemporary(tc.err); got != tc.want {
				t.Fatalf("IsTemporary(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}

	// Temporary must preserve the wrapped error for errors.Is.
	if !errors.Is(Temporary(ErrInvalidAmount), ErrInvalidAmount) {
		t.Fatal("Temporary should preserve the wrapped error for errors.Is")
	}
	if Temporary(nil) != nil {
		t.Fatal("Temporary(nil) should be nil")
	}
}

// --- full pipeline integration ---------------------------------------------

func TestPipeline_EndToEnd(t *testing.T) {
	core := &countingProcessor{behave: func(call int64, _ Payment) error {
		if call == 1 {
			return Temporary(errors.New("network blip"))
		}
		return nil
	}}
	store := NewMemoryStore()
	log := NewMemoryAuditLog()
	p := New(core,
		WithValidation(),
		WithDedup(store),
		WithRetry(3, NoBackoff),
		WithAudit(log),
	)

	// First processing: 1 temporary failure, then success on attempt 2.
	if err := p.Process(context.Background(), okPayment()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := core.calls.Load(); got != 2 {
		t.Fatalf("want 2 attempts, got %d", got)
	}
	if got := len(log.Entries()); got != 2 {
		t.Fatalf("want 2 audit entries, got %d", got)
	}

	// Re-submitting the same payment is now a no-op duplicate.
	if err := p.Process(context.Background(), okPayment()); !errors.Is(err, ErrAlreadyProcessed) {
		t.Fatalf("want ErrAlreadyProcessed, got %v", err)
	}
	if got := core.calls.Load(); got != 2 {
		t.Fatalf("core must not run again, got %d calls", got)
	}
}
