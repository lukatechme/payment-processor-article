package paymentprocessor

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestProcessorProcessesPayment(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	gateway := &recordingGateway{
		receipt: Receipt{
			TransactionID: "txn_123",
			ProcessedAt:   time.Date(2026, 6, 18, 10, 0, 0, 0, time.UTC),
		},
	}

	processor := newTestProcessor(t, gateway, store)
	payment := Payment{
		ID:          "pay_123",
		AmountCents: 10_00,
	}

	if err := processor.Process(ctx, payment); err != nil {
		t.Fatalf("process payment: %v", err)
	}

	calls := gateway.Calls()
	if len(calls) != 1 {
		t.Fatalf("gateway calls = %d, want 1", len(calls))
	}

	if calls[0].Payment != payment {
		t.Fatalf("gateway payment = %+v, want %+v", calls[0].Payment, payment)
	}

	if calls[0].IdempotencyKey != payment.ID {
		t.Fatalf("gateway idempotency key = %q, want %q", calls[0].IdempotencyKey, payment.ID)
	}

	record, err := store.Get(ctx, payment.ID)
	if err != nil {
		t.Fatalf("get payment record: %v", err)
	}

	if record.Status != PaymentStatusSucceeded {
		t.Fatalf("record status = %q, want %q", record.Status, PaymentStatusSucceeded)
	}

	if record.Receipt.TransactionID != "txn_123" {
		t.Fatalf("transaction id = %q, want txn_123", record.Receipt.TransactionID)
	}
}

func TestProcessorReturnsNilForAlreadyProcessedPayment(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	gateway := &recordingGateway{
		receipt: Receipt{TransactionID: "txn_123"},
	}

	processor := newTestProcessor(t, gateway, store)
	payment := Payment{
		ID:          "pay_123",
		AmountCents: 10_00,
	}

	if err := processor.Process(ctx, payment); err != nil {
		t.Fatalf("first process: %v", err)
	}

	if err := processor.Process(ctx, payment); err != nil {
		t.Fatalf("second process: %v", err)
	}

	if calls := gateway.Calls(); len(calls) != 1 {
		t.Fatalf("gateway calls = %d, want 1", len(calls))
	}
}

func TestProcessorRejectsPaymentIDConflict(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	gateway := &recordingGateway{
		receipt: Receipt{TransactionID: "txn_123"},
	}

	processor := newTestProcessor(t, gateway, store)
	first := Payment{
		ID:          "pay_123",
		AmountCents: 10_00,
	}
	second := Payment{
		ID:          "pay_123",
		AmountCents: 20_00,
	}

	if err := processor.Process(ctx, first); err != nil {
		t.Fatalf("first process: %v", err)
	}

	err := processor.Process(ctx, second)
	if !errors.Is(err, ErrPaymentConflict) {
		t.Fatalf("error = %v, want ErrPaymentConflict", err)
	}

	if calls := gateway.Calls(); len(calls) != 1 {
		t.Fatalf("gateway calls = %d, want 1", len(calls))
	}
}

func TestProcessorRetriesFailedPayment(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	declined := errors.New("card declined")
	gateway := &recordingGateway{
		errs: []error{declined, nil},
		receipts: []Receipt{
			{TransactionID: "txn_retry"},
		},
	}

	processor := newTestProcessor(t, gateway, store)
	payment := Payment{
		ID:          "pay_123",
		AmountCents: 10_00,
	}

	err := processor.Process(ctx, payment)
	if !errors.Is(err, declined) {
		t.Fatalf("first error = %v, want declined", err)
	}

	record, err := store.Get(ctx, payment.ID)
	if err != nil {
		t.Fatalf("get failed record: %v", err)
	}

	if record.Status != PaymentStatusFailed {
		t.Fatalf("record status after failure = %q, want %q", record.Status, PaymentStatusFailed)
	}

	if err := processor.Process(ctx, payment); err != nil {
		t.Fatalf("retry process: %v", err)
	}

	record, err = store.Get(ctx, payment.ID)
	if err != nil {
		t.Fatalf("get succeeded record: %v", err)
	}

	if record.Status != PaymentStatusSucceeded {
		t.Fatalf("record status after retry = %q, want %q", record.Status, PaymentStatusSucceeded)
	}

	if calls := gateway.Calls(); len(calls) != 2 {
		t.Fatalf("gateway calls = %d, want 2", len(calls))
	}
}

func TestProcessorRejectsConcurrentDuplicate(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	started := make(chan struct{})
	release := make(chan struct{})
	gateway := GatewayFunc(func(ctx context.Context, request ChargeRequest) (Receipt, error) {
		close(started)

		select {
		case <-ctx.Done():
			return Receipt{}, ctx.Err()
		case <-release:
			return Receipt{TransactionID: "txn_123"}, nil
		}
	})

	processor := newTestProcessor(t, gateway, store)
	payment := Payment{
		ID:          "pay_123",
		AmountCents: 10_00,
	}

	firstDone := make(chan error, 1)
	go func() {
		firstDone <- processor.Process(ctx, payment)
	}()

	<-started

	err := processor.Process(ctx, payment)
	if !errors.Is(err, ErrPaymentInFlight) {
		t.Fatalf("concurrent error = %v, want ErrPaymentInFlight", err)
	}

	close(release)

	if err := <-firstDone; err != nil {
		t.Fatalf("first process: %v", err)
	}
}

func TestProcessorRejectsInvalidPayment(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	gateway := &recordingGateway{
		receipt: Receipt{TransactionID: "txn_123"},
	}

	processor := newTestProcessor(t, gateway, store)
	err := processor.Process(ctx, Payment{
		ID:          "   ",
		AmountCents: 0,
	})

	if !errors.Is(err, ErrInvalidPayment) {
		t.Fatalf("error = %v, want ErrInvalidPayment", err)
	}

	if calls := gateway.Calls(); len(calls) != 0 {
		t.Fatalf("gateway calls = %d, want 0", len(calls))
	}
}

func TestProcessorHonorsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	store := newTestStore(t)
	gateway := &recordingGateway{
		receipt: Receipt{TransactionID: "txn_123"},
	}

	processor := newTestProcessor(t, gateway, store)
	err := processor.Process(ctx, Payment{
		ID:          "pay_123",
		AmountCents: 10_00,
	})

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}

	if calls := gateway.Calls(); len(calls) != 0 {
		t.Fatalf("gateway calls = %d, want 0", len(calls))
	}
}

func TestProcessorFinalizesFailureAfterContextCanceledByGateway(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	store := newTestStore(t)
	gateway := GatewayFunc(func(ctx context.Context, request ChargeRequest) (Receipt, error) {
		cancel()
		return Receipt{}, ctx.Err()
	})

	processor := newTestProcessor(t, gateway, store)
	payment := Payment{
		ID:          "pay_123",
		AmountCents: 10_00,
	}

	err := processor.Process(ctx, payment)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}

	record, err := store.Get(context.Background(), payment.ID)
	if err != nil {
		t.Fatalf("get payment record: %v", err)
	}

	if record.Status != PaymentStatusFailed {
		t.Fatalf("record status = %q, want %q", record.Status, PaymentStatusFailed)
	}
}

func TestProcessorRejectsNilContext(t *testing.T) {
	store := newTestStore(t)
	gateway := &recordingGateway{
		receipt: Receipt{TransactionID: "txn_123"},
	}

	processor := newTestProcessor(t, gateway, store)
	err := processor.Process(nil, Payment{
		ID:          "pay_123",
		AmountCents: 10_00,
	})

	if !errors.Is(err, ErrNilContext) {
		t.Fatalf("error = %v, want ErrNilContext", err)
	}
}

func TestNilProcessorReturnsDependencyError(t *testing.T) {
	var processor *Processor

	err := processor.Process(context.Background(), Payment{
		ID:          "pay_123",
		AmountCents: 10_00,
	})

	if !errors.Is(err, ErrNilDependency) {
		t.Fatalf("error = %v, want ErrNilDependency", err)
	}
}

func TestInMemoryStoreZeroValueIsUsable(t *testing.T) {
	ctx := context.Background()
	var store InMemoryStore
	payment := Payment{
		ID:          "pay_123",
		AmountCents: 10_00,
	}

	if _, err := store.Reserve(ctx, payment); err != nil {
		t.Fatalf("reserve with zero-value store: %v", err)
	}

	if err := store.MarkSucceeded(ctx, payment.ID, Receipt{TransactionID: "txn_123"}); err != nil {
		t.Fatalf("mark succeeded with zero-value store: %v", err)
	}

	record, err := store.Get(ctx, payment.ID)
	if err != nil {
		t.Fatalf("get with zero-value store: %v", err)
	}

	if record.Status != PaymentStatusSucceeded {
		t.Fatalf("record status = %q, want %q", record.Status, PaymentStatusSucceeded)
	}
}

func TestInMemoryStoreRejectsNilContext(t *testing.T) {
	var store InMemoryStore

	_, err := store.Get(nil, "pay_123")
	if !errors.Is(err, ErrNilContext) {
		t.Fatalf("error = %v, want ErrNilContext", err)
	}
}

func TestProcessorRejectsNilDependencies(t *testing.T) {
	store := newTestStore(t)
	gateway := &recordingGateway{}

	tests := []struct {
		name string
		err  error
	}{
		{
			name: "gateway",
			err: func() error {
				_, err := NewProcessor(nil, store)
				return err
			}(),
		},
		{
			name: "store",
			err: func() error {
				_, err := NewProcessor(gateway, nil)
				return err
			}(),
		},
		{
			name: "validator",
			err: func() error {
				_, err := NewProcessor(gateway, store, WithValidator(nil))
				return err
			}(),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if !errors.Is(test.err, ErrNilDependency) {
				t.Fatalf("error = %v, want ErrNilDependency", test.err)
			}
		})
	}
}

func newTestStore(t *testing.T) *InMemoryStore {
	t.Helper()

	now := time.Date(2026, 6, 18, 10, 0, 0, 0, time.UTC)
	store, err := NewInMemoryStore(WithClock(ClockFunc(func() time.Time {
		return now
	})))
	if err != nil {
		t.Fatalf("new store: %v", err)
	}

	return store
}

func newTestProcessor(t *testing.T, gateway Gateway, store PaymentStore) *Processor {
	t.Helper()

	processor, err := NewProcessor(gateway, store)
	if err != nil {
		t.Fatalf("new processor: %v", err)
	}

	return processor
}

type recordingGateway struct {
	mu       sync.Mutex
	calls    []ChargeRequest
	errs     []error
	receipts []Receipt
	receipt  Receipt
}

func (g *recordingGateway) Charge(ctx context.Context, request ChargeRequest) (Receipt, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.calls = append(g.calls, request)

	if len(g.errs) > 0 {
		err := g.errs[0]
		g.errs = g.errs[1:]
		if err != nil {
			return Receipt{}, err
		}
	}

	if len(g.receipts) > 0 {
		receipt := g.receipts[0]
		g.receipts = g.receipts[1:]
		return receipt, nil
	}

	return g.receipt, nil
}

func (g *recordingGateway) Calls() []ChargeRequest {
	g.mu.Lock()
	defer g.mu.Unlock()

	calls := make([]ChargeRequest, len(g.calls))
	copy(calls, g.calls)
	return calls
}
