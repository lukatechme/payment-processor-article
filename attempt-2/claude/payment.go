// Package payment provides a small, composable payment processing module.
//
// The entry point is [PaymentProcessor], implemented by [Processor], which
// wraps an underlying payment [Gateway] with four concerns:
//
//   - validation: payments with a non-positive amount are rejected;
//   - duplicate protection: a payment is charged at most once per ID;
//   - retry: temporary gateway failures are retried (up to a configurable limit);
//   - audit: every attempt is written to an [AuditLog].
package payment

import "context"

// Payment is the unit of work handled by the module.
type Payment struct {
	// ID uniquely identifies the payment and is the idempotency key used for
	// duplicate protection.
	ID string
	// AmountCents is the amount to charge, in the smallest currency unit
	// (e.g. cents). It must be strictly positive.
	AmountCents int64
}

// Validate reports whether the payment is well formed. It is called by
// [Processor.Process] before any side effects occur.
func (p Payment) Validate() error {
	if p.ID == "" {
		return ErrMissingID
	}
	if p.AmountCents <= 0 {
		return ErrInvalidAmount
	}
	return nil
}

// PaymentProcessor is the operation the module is built around.
type PaymentProcessor interface {
	Process(ctx context.Context, payment Payment) error
}

// Gateway is the underlying payment operation that actually moves money.
// It is the dependency that [Processor] validates, deduplicates, retries and
// audits around. Implementations should return a temporary error (see
// [IsTemporary]) for transient failures that are worth retrying.
type Gateway interface {
	Charge(ctx context.Context, payment Payment) error
}

// GatewayFunc adapts an ordinary function to the [Gateway] interface.
type GatewayFunc func(ctx context.Context, payment Payment) error

// Charge calls f(ctx, payment).
func (f GatewayFunc) Charge(ctx context.Context, payment Payment) error {
	return f(ctx, payment)
}
