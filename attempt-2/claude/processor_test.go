package payment

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
)

// stubGateway is a configurable test [Gateway]. fn receives the 1-based call
// number and returns the error the gateway should produce for that call.
type stubGateway struct {
	mu    sync.Mutex
	calls int
	fn    func(call int) error
}

func (g *stubGateway) Charge(_ context.Context, _ Payment) error {
	g.mu.Lock()
	g.calls++
	n := g.calls
	g.mu.Unlock()
	if g.fn == nil {
		return nil
	}
	return g.fn(n)
}

func (g *stubGateway) Calls() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls
}

// newTestProcessor wires a processor with explicit in-memory store and audit
// log so tests can inspect them, plus any extra options.
func newTestProcessor(t *testing.T, gw Gateway, opts ...Option) (*Processor, *InMemoryAuditLog, *InMemoryStore) {
	t.Helper()
	audit := NewInMemoryAuditLog()
	store := NewInMemoryStore()
	p, err := NewProcessor(gw, store, audit, opts...)
	if err != nil {
		t.Fatalf("NewProcessor: %v", err)
	}
	return p, audit, store
}

// --- Requirement 1: validation -------------------------------------------------

func TestProcess_RejectsNonPositiveAmount(t *testing.T) {
	for _, amount := range []int64{0, -1, -100} {
		t.Run(fmt.Sprintf("amount=%d", amount), func(t *testing.T) {
			gw := &stubGateway{}
			p, audit, _ := newTestProcessor(t, gw)

			err := p.Process(context.Background(), Payment{ID: "p1", AmountCents: amount})
			if !errors.Is(err, ErrInvalidAmount) {
				t.Fatalf("got %v, want ErrInvalidAmount", err)
			}
			if gw.Calls() != 0 {
				t.Fatalf("gateway called %d times, want 0", gw.Calls())
			}
			// The rejection must still be audited.
			entries := audit.Entries()
			if len(entries) != 1 || entries[0].Success || !errors.Is(entries[0].Err, ErrInvalidAmount) {
				t.Fatalf("unexpected audit entries: %+v", entries)
			}
		})
	}
}

func TestProcess_RejectsMissingID(t *testing.T) {
	gw := &stubGateway{}
	p, _, _ := newTestProcessor(t, gw)

	err := p.Process(context.Background(), Payment{ID: "", AmountCents: 100})
	if !errors.Is(err, ErrMissingID) {
		t.Fatalf("got %v, want ErrMissingID", err)
	}
	if gw.Calls() != 0 {
		t.Fatalf("gateway called %d times, want 0", gw.Calls())
	}
}

// --- Requirement 2: duplicate protection ---------------------------------------

func TestProcess_DuplicateNotChargedTwice(t *testing.T) {
	gw := &stubGateway{} // always succeeds
	p, audit, _ := newTestProcessor(t, gw)
	pay := Payment{ID: "p1", AmountCents: 100}

	if err := p.Process(context.Background(), pay); err != nil {
		t.Fatalf("first Process: %v", err)
	}
	err := p.Process(context.Background(), pay)
	if !errors.Is(err, ErrAlreadyProcessed) {
		t.Fatalf("second Process: got %v, want ErrAlreadyProcessed", err)
	}
	if gw.Calls() != 1 {
		t.Fatalf("gateway called %d times, want 1", gw.Calls())
	}

	// The duplicate skip is audited as a pre-gateway (attempt 0) event.
	last := audit.Entries()[len(audit.Entries())-1]
	if last.Attempt != 0 || last.Success || !errors.Is(last.Err, ErrAlreadyProcessed) {
		t.Fatalf("unexpected duplicate audit entry: %+v", last)
	}
}

func TestProcess_FailedPaymentIsNotMarkedProcessed(t *testing.T) {
	// A permanently failing payment must remain retryable by a later call,
	// i.e. it must not be recorded as processed.
	permanent := errors.New("card declined")
	gw := &stubGateway{fn: func(int) error { return permanent }}
	p, _, store := newTestProcessor(t, gw)
	pay := Payment{ID: "p1", AmountCents: 100}

	if err := p.Process(context.Background(), pay); !errors.Is(err, permanent) {
		t.Fatalf("got %v, want permanent error", err)
	}
	if ok, _ := store.IsProcessed(context.Background(), pay.ID); ok {
		t.Fatal("failed payment was marked processed")
	}
	// A subsequent call reaches the gateway again (not blocked as duplicate).
	_ = p.Process(context.Background(), pay)
	if gw.Calls() != 2 {
		t.Fatalf("gateway called %d times, want 2", gw.Calls())
	}
}

// --- Requirement 3: retry on temporary failures --------------------------------

func TestProcess_RetriesTemporaryThenSucceeds(t *testing.T) {
	// Fail temporarily on calls 1 and 2, succeed on call 3.
	gw := &stubGateway{fn: func(call int) error {
		if call < 3 {
			return Temporary(errors.New("network blip"))
		}
		return nil
	}}
	p, audit, store := newTestProcessor(t, gw)

	err := p.Process(context.Background(), Payment{ID: "p1", AmountCents: 100})
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if gw.Calls() != 3 {
		t.Fatalf("gateway called %d times, want 3", gw.Calls())
	}
	if ok, _ := store.IsProcessed(context.Background(), "p1"); !ok {
		t.Fatal("successful payment not marked processed")
	}
	// Audit: two failed attempts then one success.
	want := []struct {
		attempt int
		success bool
	}{{1, false}, {2, false}, {3, true}}
	entries := audit.Entries()
	if len(entries) != len(want) {
		t.Fatalf("got %d audit entries, want %d: %+v", len(entries), len(want), entries)
	}
	for i, w := range want {
		if entries[i].Attempt != w.attempt || entries[i].Success != w.success {
			t.Fatalf("entry %d = %+v, want attempt=%d success=%v", i, entries[i], w.attempt, w.success)
		}
	}
}

func TestProcess_StopsAfterMaxAttempts(t *testing.T) {
	wrapped := errors.New("gateway unavailable")
	gw := &stubGateway{fn: func(int) error { return Temporary(wrapped) }}
	p, audit, _ := newTestProcessor(t, gw)

	err := p.Process(context.Background(), Payment{ID: "p1", AmountCents: 100})
	if err == nil {
		t.Fatal("expected error after exhausting retries")
	}
	if !errors.Is(err, wrapped) {
		t.Fatalf("final error %v does not wrap the underlying cause", err)
	}
	if gw.Calls() != DefaultMaxAttempts {
		t.Fatalf("gateway called %d times, want %d", gw.Calls(), DefaultMaxAttempts)
	}
	if n := len(audit.Entries()); n != DefaultMaxAttempts {
		t.Fatalf("got %d audit entries, want %d", n, DefaultMaxAttempts)
	}
}

func TestProcess_DoesNotRetryPermanentError(t *testing.T) {
	permanent := errors.New("insufficient funds")
	gw := &stubGateway{fn: func(int) error { return permanent }}
	p, audit, _ := newTestProcessor(t, gw)

	err := p.Process(context.Background(), Payment{ID: "p1", AmountCents: 100})
	if !errors.Is(err, permanent) {
		t.Fatalf("got %v, want permanent error", err)
	}
	if gw.Calls() != 1 {
		t.Fatalf("gateway called %d times, want 1 (no retry)", gw.Calls())
	}
	if n := len(audit.Entries()); n != 1 {
		t.Fatalf("got %d audit entries, want 1", n)
	}
}

func TestProcess_RespectsCustomMaxAttempts(t *testing.T) {
	gw := &stubGateway{fn: func(int) error { return Temporary(errors.New("blip")) }}
	p, _, _ := newTestProcessor(t, gw, WithMaxAttempts(5))

	_ = p.Process(context.Background(), Payment{ID: "p1", AmountCents: 100})
	if gw.Calls() != 5 {
		t.Fatalf("gateway called %d times, want 5", gw.Calls())
	}
}

// customTemporary exercises the TemporaryError interface path of IsTemporary.
type customTemporary struct{ temporary bool }

func (e customTemporary) Error() string   { return "custom" }
func (e customTemporary) Temporary() bool { return e.temporary }

func TestIsTemporary(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"plain", errors.New("x"), false},
		{"sentinel wrapped", fmt.Errorf("wrap: %w", ErrTemporary), true},
		{"helper", Temporary(errors.New("x")), true},
		{"helper wrapped", fmt.Errorf("wrap: %w", Temporary(errors.New("x"))), true},
		{"interface true", customTemporary{true}, true},
		{"interface false", customTemporary{false}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IsTemporary(c.err); got != c.want {
				t.Fatalf("IsTemporary(%v) = %v, want %v", c.err, got, c.want)
			}
		})
	}
}

// --- Context handling ----------------------------------------------------------

func TestProcess_HonorsCancelledContext(t *testing.T) {
	gw := &stubGateway{}
	p, _, _ := newTestProcessor(t, gw)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := p.Process(ctx, Payment{ID: "p1", AmountCents: 100})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if gw.Calls() != 0 {
		t.Fatalf("gateway called %d times, want 0", gw.Calls())
	}
}

// --- Concurrency / duplicate protection under load -----------------------------

func TestProcess_ConcurrentSameIDChargedOnce(t *testing.T) {
	gw := &stubGateway{} // always succeeds
	p, _, _ := newTestProcessor(t, gw)
	pay := Payment{ID: "p1", AmountCents: 100}

	const n = 50
	var wg sync.WaitGroup
	var success, duplicate int64
	var mu sync.Mutex
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			err := p.Process(context.Background(), pay)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				success++
			case errors.Is(err, ErrAlreadyProcessed):
				duplicate++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()

	if gw.Calls() != 1 {
		t.Fatalf("gateway called %d times, want exactly 1", gw.Calls())
	}
	if success != 1 || duplicate != n-1 {
		t.Fatalf("success=%d duplicate=%d, want 1 and %d", success, duplicate, n-1)
	}
}

func TestNewProcessor_NilGateway(t *testing.T) {
	if _, err := NewProcessor(nil, nil, nil); err == nil {
		t.Fatal("expected error for nil gateway")
	}
}
