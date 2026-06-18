package payment

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeGateway is a programmable, call-counting Gateway for tests.
type fakeGateway struct {
	mu     sync.Mutex
	calls  int
	charge func(Payment) (Charge, error)
}

func (g *fakeGateway) Charge(_ context.Context, p Payment) (Charge, error) {
	g.mu.Lock()
	g.calls++
	fn := g.charge
	g.mu.Unlock()
	if fn != nil {
		return fn(p)
	}
	return Charge{Reference: "ch_" + p.ID}, nil
}

func (g *fakeGateway) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls
}

// failingFinishStore wraps a store and fails Finish, to exercise the
// record-failure branches.
type failingFinishStore struct {
	IdempotencyStore
}

func (s failingFinishStore) Finish(context.Context, string, Record) error {
	return errors.New("datastore unavailable")
}

func newProcessor(t *testing.T, gw Gateway, opts ...MemoryStoreOption) *Processor {
	t.Helper()
	p, err := NewProcessor(gw, NewMemoryStore(opts...))
	if err != nil {
		t.Fatalf("NewProcessor: %v", err)
	}
	return p
}

func samplePayment() Payment {
	return Payment{ID: "pay_1", AmountCents: 2500, Currency: "USD"}
}

func TestNewProcessorValidatesDependencies(t *testing.T) {
	if _, err := NewProcessor(nil, NewMemoryStore()); err == nil {
		t.Error("NewProcessor(nil gateway) = nil error, want error")
	}
	if _, err := NewProcessor(&fakeGateway{}, nil); err == nil {
		t.Error("NewProcessor(nil store) = nil error, want error")
	}
}

func TestProcessChargesValidPayment(t *testing.T) {
	gw := &fakeGateway{}
	p := newProcessor(t, gw)

	if err := p.Process(context.Background(), samplePayment()); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if gw.count() != 1 {
		t.Fatalf("gateway calls = %d, want 1", gw.count())
	}
}

func TestProcessIsIdempotentOnSuccess(t *testing.T) {
	gw := &fakeGateway{}
	p := newProcessor(t, gw)
	ctx := context.Background()
	pay := samplePayment()

	for i := 0; i < 3; i++ {
		if err := p.Process(ctx, pay); err != nil {
			t.Fatalf("Process attempt %d: %v", i, err)
		}
	}
	if gw.count() != 1 {
		t.Fatalf("gateway calls = %d, want 1 (idempotent)", gw.count())
	}
}

func TestProcessInvalidPaymentSkipsGateway(t *testing.T) {
	gw := &fakeGateway{}
	p := newProcessor(t, gw)

	err := p.Process(context.Background(), Payment{ID: "", AmountCents: -1, Currency: "usd"})
	if !errors.Is(err, ErrInvalidPayment) {
		t.Fatalf("Process(invalid) = %v, want ErrInvalidPayment", err)
	}
	if gw.count() != 0 {
		t.Fatalf("gateway calls = %d, want 0 for invalid input", gw.count())
	}
}

func TestProcessCanceledContextSkipsGateway(t *testing.T) {
	gw := &fakeGateway{}
	p := newProcessor(t, gw)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := p.Process(ctx, samplePayment())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Process(canceled) = %v, want context.Canceled", err)
	}
	if gw.count() != 0 {
		t.Fatalf("gateway calls = %d, want 0 for canceled context", gw.count())
	}
}

func TestProcessDeclineIsTerminalAndCached(t *testing.T) {
	gw := &fakeGateway{charge: func(Payment) (Charge, error) {
		return Charge{}, &DeclineError{Code: "do_not_honor", Reason: "issuer declined"}
	}}
	p := newProcessor(t, gw)
	ctx := context.Background()
	pay := samplePayment()

	err := p.Process(ctx, pay)
	if !errors.Is(err, ErrDeclined) {
		t.Fatalf("Process = %v, want ErrDeclined", err)
	}

	// Replaying returns the cached decline without calling the gateway again.
	err = p.Process(ctx, pay)
	if !errors.Is(err, ErrDeclined) {
		t.Fatalf("replay = %v, want ErrDeclined", err)
	}
	if gw.count() != 1 {
		t.Fatalf("gateway calls = %d, want 1 (decline cached)", gw.count())
	}
}

func TestProcessTransientErrorReleasesClaimForRetry(t *testing.T) {
	var fail = true
	gw := &fakeGateway{charge: func(Payment) (Charge, error) {
		if fail {
			return Charge{}, &TransientError{Err: errors.New("connection reset")}
		}
		return Charge{Reference: "ch_ok"}, nil
	}}
	p := newProcessor(t, gw)
	ctx := context.Background()
	pay := samplePayment()

	err := p.Process(ctx, pay)
	if !errors.Is(err, ErrGateway) {
		t.Fatalf("Process = %v, want ErrGateway", err)
	}

	// The claim was released, so a retry proceeds and can succeed.
	fail = false
	if err := p.Process(ctx, pay); err != nil {
		t.Fatalf("retry after transient error: %v", err)
	}
	if gw.count() != 2 {
		t.Fatalf("gateway calls = %d, want 2 (initial + retry)", gw.count())
	}
}

func TestProcessAmbiguousErrorRetainsClaim(t *testing.T) {
	clock := newTestClock()
	gw := &fakeGateway{charge: func(Payment) (Charge, error) {
		return Charge{}, errors.New("unexpected EOF")
	}}
	store := NewMemoryStore(withClock(clock.now), WithClaimTTL(time.Minute))
	p, err := NewProcessor(gw, store)
	if err != nil {
		t.Fatalf("NewProcessor: %v", err)
	}
	ctx := context.Background()
	pay := samplePayment()

	if err := p.Process(ctx, pay); !errors.Is(err, ErrGateway) {
		t.Fatalf("Process = %v, want ErrGateway", err)
	}

	// The claim is retained: an immediate retry is rejected as in-progress
	// rather than charging again.
	if err := p.Process(ctx, pay); !errors.Is(err, ErrInProgress) {
		t.Fatalf("immediate retry = %v, want ErrInProgress", err)
	}
	if gw.count() != 1 {
		t.Fatalf("gateway calls = %d, want 1 (claim retained)", gw.count())
	}

	// Once the claim goes stale it becomes recoverable.
	clock.advance(2 * time.Minute)
	gw.mu.Lock()
	gw.charge = nil // succeed on the recovery attempt
	gw.mu.Unlock()
	if err := p.Process(ctx, pay); err != nil {
		t.Fatalf("recovery attempt: %v", err)
	}
}

func TestProcessSurfacesRecordFailure(t *testing.T) {
	gw := &fakeGateway{}
	store := failingFinishStore{IdempotencyStore: NewMemoryStore()}
	p, err := NewProcessor(gw, store)
	if err != nil {
		t.Fatalf("NewProcessor: %v", err)
	}

	err = p.Process(context.Background(), samplePayment())
	if err == nil || !strings.Contains(err.Error(), "record success") {
		t.Fatalf("Process = %v, want a record-success failure", err)
	}
}

func TestProcessConcurrentSamePaymentChargesOnce(t *testing.T) {
	gw := &fakeGateway{charge: func(p Payment) (Charge, error) {
		// Hold the claim briefly so concurrent callers observe in-progress.
		time.Sleep(5 * time.Millisecond)
		return Charge{Reference: "ch_" + p.ID}, nil
	}}
	p := newProcessor(t, gw)
	ctx := context.Background()
	pay := samplePayment()

	const n = 50
	var wg sync.WaitGroup
	errs := make([]error, n)
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			errs[i] = p.Process(ctx, pay)
		}(i)
	}
	wg.Wait()

	if gw.count() != 1 {
		t.Fatalf("gateway calls = %d, want exactly 1 under concurrency", gw.count())
	}

	var success, inProgress int
	for _, err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrInProgress):
			inProgress++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if success == 0 {
		t.Fatal("no caller observed success")
	}
	if success+inProgress != n {
		t.Fatalf("accounted %d results, want %d", success+inProgress, n)
	}
}
