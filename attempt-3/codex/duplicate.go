package payment

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// DuplicateStore tracks payment IDs that are in progress or completed.
type DuplicateStore interface {
	TryStart(id string) error
	MarkProcessed(id string) error
	MarkFailed(id string) error
}

type paymentStatus uint8

const (
	paymentInProgress paymentStatus = iota + 1
	paymentProcessed
)

// InMemoryDuplicateStore is a thread-safe DuplicateStore implementation.
// It is useful for tests and single-process applications.
type InMemoryDuplicateStore struct {
	mu       sync.Mutex
	statuses map[string]paymentStatus
}

// NewInMemoryDuplicateStore creates an empty in-memory duplicate store.
func NewInMemoryDuplicateStore() *InMemoryDuplicateStore {
	return &InMemoryDuplicateStore{
		statuses: make(map[string]paymentStatus),
	}
}

// TryStart reserves id for processing.
func (s *InMemoryDuplicateStore) TryStart(id string) error {
	if s == nil {
		return ErrNilDuplicateStore
	}
	if id == "" {
		return fmt.Errorf("%w: payment id is required", ErrInvalidPaymentID)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	switch s.statuses[id] {
	case paymentProcessed:
		return fmt.Errorf("%w: %s", ErrAlreadyProcessed, id)
	case paymentInProgress:
		return fmt.Errorf("%w: %s", ErrAlreadyProcessing, id)
	default:
		s.statuses[id] = paymentInProgress
		return nil
	}
}

// MarkProcessed marks id as successfully processed.
func (s *InMemoryDuplicateStore) MarkProcessed(id string) error {
	if s == nil {
		return ErrNilDuplicateStore
	}
	if id == "" {
		return fmt.Errorf("%w: payment id is required", ErrInvalidPaymentID)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.statuses[id] = paymentProcessed
	return nil
}

// MarkFailed releases id after a failed processing attempt.
func (s *InMemoryDuplicateStore) MarkFailed(id string) error {
	if s == nil {
		return ErrNilDuplicateStore
	}
	if id == "" {
		return fmt.Errorf("%w: payment id is required", ErrInvalidPaymentID)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.statuses[id] == paymentInProgress {
		delete(s.statuses, id)
	}

	return nil
}

// DuplicateProtection prevents a payment ID from being processed twice.
func DuplicateProtection(store DuplicateStore) Middleware {
	return func(next PaymentProcessor) PaymentProcessor {
		next = normalizeProcessor(next)

		return ProcessorFunc(func(ctx context.Context, payment Payment) error {
			ctx = normalizeContext(ctx)
			if err := ctx.Err(); err != nil {
				return err
			}

			if store == nil {
				return ErrNilDuplicateStore
			}

			if err := store.TryStart(payment.ID); err != nil {
				return err
			}

			if err := next.Process(ctx, payment); err != nil {
				if markErr := store.MarkFailed(payment.ID); markErr != nil {
					return errors.Join(err, markErr)
				}

				return err
			}

			return store.MarkProcessed(payment.ID)
		})
	}
}
