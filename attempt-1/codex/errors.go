package paymentprocessor

import (
	"errors"
	"fmt"
	"strings"
)

var (
	ErrInvalidPayment   = errors.New("invalid payment")
	ErrNilContext       = errors.New("nil context")
	ErrNilDependency    = errors.New("nil dependency")
	ErrPaymentConflict  = errors.New("payment conflicts with existing payment")
	ErrPaymentInFlight  = errors.New("payment is already in flight")
	ErrPaymentNotFound  = errors.New("payment not found")
	ErrPaymentStore     = errors.New("payment store error")
	ErrProcessorStopped = errors.New("payment processor stopped")
)

// FieldError describes a single validation problem.
type FieldError struct {
	Field  string
	Reason string
}

// ValidationError contains one or more validation problems.
type ValidationError struct {
	Problems []FieldError
}

// Error implements error.
func (e ValidationError) Error() string {
	if len(e.Problems) == 0 {
		return ErrInvalidPayment.Error()
	}

	parts := make([]string, 0, len(e.Problems))
	for _, problem := range e.Problems {
		parts = append(parts, fmt.Sprintf("%s %s", problem.Field, problem.Reason))
	}

	return fmt.Sprintf("%s: %s", ErrInvalidPayment, strings.Join(parts, "; "))
}

// Unwrap allows errors.Is(err, ErrInvalidPayment).
func (e ValidationError) Unwrap() error {
	return ErrInvalidPayment
}

// ConflictError reports that the same payment ID was used for different data.
type ConflictError struct {
	PaymentID string
}

// Error implements error.
func (e ConflictError) Error() string {
	if e.PaymentID == "" {
		return ErrPaymentConflict.Error()
	}
	return fmt.Sprintf("%s: %q", ErrPaymentConflict, e.PaymentID)
}

// Unwrap allows errors.Is(err, ErrPaymentConflict).
func (e ConflictError) Unwrap() error {
	return ErrPaymentConflict
}

// DependencyError reports an invalid dependency supplied to the processor.
type DependencyError struct {
	Name string
}

// Error implements error.
func (e DependencyError) Error() string {
	if e.Name == "" {
		return ErrNilDependency.Error()
	}
	return fmt.Sprintf("%s: %s", ErrNilDependency, e.Name)
}

// Unwrap allows errors.Is(err, ErrNilDependency).
func (e DependencyError) Unwrap() error {
	return ErrNilDependency
}
