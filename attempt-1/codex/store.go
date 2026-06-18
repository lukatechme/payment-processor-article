package paymentprocessor

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// PaymentStatus describes a payment's lifecycle state.
type PaymentStatus string

const (
	PaymentStatusPending   PaymentStatus = "pending"
	PaymentStatusSucceeded PaymentStatus = "succeeded"
	PaymentStatusFailed    PaymentStatus = "failed"
)

// PaymentRecord is the persisted view of a payment.
type PaymentRecord struct {
	Payment   Payment
	Status    PaymentStatus
	Receipt   Receipt
	Failure   string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Reservation is returned when a processor reserves a payment for processing.
type Reservation struct {
	Record           PaymentRecord
	AlreadyProcessed bool
}

// PaymentStore owns idempotency and payment state transitions.
type PaymentStore interface {
	Reserve(ctx context.Context, payment Payment) (Reservation, error)
	MarkSucceeded(ctx context.Context, paymentID string, receipt Receipt) error
	MarkFailed(ctx context.Context, paymentID string, cause error) error
	Get(ctx context.Context, paymentID string) (PaymentRecord, error)
}

// Clock provides the current time.
type Clock interface {
	Now() time.Time
}

// ClockFunc adapts a function into a Clock.
type ClockFunc func() time.Time

// Now implements Clock.
func (f ClockFunc) Now() time.Time {
	return f()
}

// SystemClock reads time from the local system clock.
type SystemClock struct{}

// Now implements Clock.
func (SystemClock) Now() time.Time {
	return time.Now().UTC()
}

// InMemoryStore is a concurrency-safe PaymentStore useful for tests and small deployments.
type InMemoryStore struct {
	mu      sync.Mutex
	clock   Clock
	records map[string]PaymentRecord
}

// NewInMemoryStore creates an empty in-memory payment store.
func NewInMemoryStore(options ...StoreOption) (*InMemoryStore, error) {
	store := &InMemoryStore{
		clock:   SystemClock{},
		records: make(map[string]PaymentRecord),
	}

	for _, option := range options {
		if option == nil {
			return nil, DependencyError{Name: "store option"}
		}

		if err := option(store); err != nil {
			return nil, err
		}
	}

	return store, nil
}

// StoreOption customizes an InMemoryStore.
type StoreOption func(*InMemoryStore) error

// WithClock overrides the store clock.
func WithClock(clock Clock) StoreOption {
	return func(store *InMemoryStore) error {
		if clock == nil {
			return DependencyError{Name: "clock"}
		}

		store.clock = clock
		return nil
	}
}

// Reserve implements PaymentStore.
func (s *InMemoryStore) Reserve(ctx context.Context, payment Payment) (Reservation, error) {
	if err := contextError(ctx); err != nil {
		return Reservation{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitializedLocked()

	now := s.clock.Now()
	record, ok := s.records[payment.ID]
	if !ok {
		record = PaymentRecord{
			Payment:   payment,
			Status:    PaymentStatusPending,
			CreatedAt: now,
			UpdatedAt: now,
		}
		s.records[payment.ID] = record
		return Reservation{Record: record}, nil
	}

	if !samePayment(record.Payment, payment) {
		return Reservation{}, ConflictError{PaymentID: payment.ID}
	}

	switch record.Status {
	case PaymentStatusSucceeded:
		return Reservation{Record: record, AlreadyProcessed: true}, nil
	case PaymentStatusPending:
		return Reservation{}, ErrPaymentInFlight
	case PaymentStatusFailed:
		record.Status = PaymentStatusPending
		record.Failure = ""
		record.UpdatedAt = now
		s.records[payment.ID] = record
		return Reservation{Record: record}, nil
	default:
		return Reservation{}, fmt.Errorf("%w: unknown status %q for payment %q", ErrPaymentStore, record.Status, payment.ID)
	}
}

// MarkSucceeded implements PaymentStore.
func (s *InMemoryStore) MarkSucceeded(ctx context.Context, paymentID string, receipt Receipt) error {
	if err := contextError(ctx); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitializedLocked()

	record, ok := s.records[paymentID]
	if !ok {
		return ErrPaymentNotFound
	}

	record.Status = PaymentStatusSucceeded
	record.Receipt = receipt
	record.Failure = ""
	record.UpdatedAt = s.clock.Now()
	s.records[paymentID] = record

	return nil
}

// MarkFailed implements PaymentStore.
func (s *InMemoryStore) MarkFailed(ctx context.Context, paymentID string, cause error) error {
	if err := contextError(ctx); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitializedLocked()

	record, ok := s.records[paymentID]
	if !ok {
		return ErrPaymentNotFound
	}

	record.Status = PaymentStatusFailed
	if cause != nil {
		record.Failure = cause.Error()
	}
	record.UpdatedAt = s.clock.Now()
	s.records[paymentID] = record

	return nil
}

// Get implements PaymentStore.
func (s *InMemoryStore) Get(ctx context.Context, paymentID string) (PaymentRecord, error) {
	if err := contextError(ctx); err != nil {
		return PaymentRecord{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitializedLocked()

	record, ok := s.records[paymentID]
	if !ok {
		return PaymentRecord{}, ErrPaymentNotFound
	}

	return record, nil
}

func (s *InMemoryStore) ensureInitializedLocked() {
	if s.clock == nil {
		s.clock = SystemClock{}
	}

	if s.records == nil {
		s.records = make(map[string]PaymentRecord)
	}
}

func contextError(ctx context.Context) error {
	if ctx == nil {
		return ErrNilContext
	}

	return ctx.Err()
}

func samePayment(left Payment, right Payment) bool {
	return left.ID == right.ID && left.AmountCents == right.AmountCents
}
