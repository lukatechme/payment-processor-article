package payment

import (
	"context"
	"errors"
)

// PaymentProcessor is the public processing operation.
type PaymentProcessor interface {
	Process(ctx context.Context, payment Payment) error
}

// Payment is the minimal domain model supported by the processor.
type Payment struct {
	ID          string
	AmountCents int64
}

// PaymentOperation is the external side-effecting payment operation.
type PaymentOperation interface {
	Charge(ctx context.Context, payment Payment) error
}

// PaymentOperationFunc adapts a function into a PaymentOperation.
type PaymentOperationFunc func(ctx context.Context, payment Payment) error

func (f PaymentOperationFunc) Charge(ctx context.Context, payment Payment) error {
	return f(ctx, payment)
}

var (
	ErrInvalidPaymentAmount = errors.New("payment amount must be greater than zero")
	ErrMissingPaymentID     = errors.New("payment id is required")
	ErrAlreadyProcessed     = errors.New("payment has already been processed")
	ErrPaymentInProgress    = errors.New("payment processing is already in progress")
	ErrMissingOperation     = errors.New("payment operation is required")
)

// TemporaryError marks an error as retryable.
type TemporaryError interface {
	error
	Temporary() bool
}

// IsTemporary reports whether err is retryable.
func IsTemporary(err error) bool {
	var temporary TemporaryError
	return errors.As(err, &temporary) && temporary.Temporary()
}

type temporaryError struct {
	err error
}

// NewTemporaryError wraps err so the processor treats it as retryable.
func NewTemporaryError(err error) error {
	if err == nil {
		return nil
	}

	return temporaryError{err: err}
}

func (e temporaryError) Error() string {
	return e.err.Error()
}

func (e temporaryError) Unwrap() error {
	return e.err
}

func (e temporaryError) Temporary() bool {
	return true
}
