// Package payment provides a small, composable payment-processing pipeline.
//
// The pipeline is built around a single operation:
//
//	type PaymentProcessor interface {
//	    Process(ctx context.Context, payment Payment) error
//	}
//
// Cross-cutting rules — validation, duplicate protection, retries and audit
// logging — are implemented as independent middlewares that wrap a core
// PaymentProcessor. Each middleware can be enabled, disabled or reordered
// without changing the core operation, satisfying the open/closed principle.
//
// A pipeline is assembled either with the high-level New constructor and its
// functional options, or directly with Chain for full control over ordering:
//
//	core := payment.ProcessorFunc(func(ctx context.Context, p payment.Payment) error {
//	    return gateway.Charge(ctx, p.ID, p.AmountCents)
//	})
//
//	processor := payment.New(core,
//	    payment.WithValidation(),
//	    payment.WithDedup(payment.NewMemoryStore()),
//	    payment.WithRetry(3, payment.ExponentialBackoff(50*time.Millisecond, time.Second)),
//	    payment.WithAudit(payment.NewMemoryAuditLog()),
//	)
//
//	err := processor.Process(ctx, payment.Payment{ID: "p-1", AmountCents: 4200})
package payment

import "context"

// Payment is the unit of work flowing through the pipeline.
//
// It carries at minimum an identifier and an amount, and may be extended with
// additional fields (currency, customer, metadata, ...) without affecting the
// pipeline: middlewares only depend on the fields they use.
type Payment struct {
	// ID uniquely identifies the payment. It is used as the idempotency key by
	// the duplicate-protection middleware and is recorded in the audit log, so
	// it must be stable across retries of the same logical payment.
	ID string

	// AmountCents is the amount to charge, expressed in the currency's minor
	// units (e.g. cents). Integer money avoids floating-point rounding errors.
	AmountCents int64
}

// PaymentProcessor processes a single payment.
//
// Implementations must honour ctx: if it is cancelled or its deadline is
// exceeded, Process should stop as soon as practical and return ctx.Err().
//
// A nil error means the payment was processed successfully. Any non-nil error
// means it was not; callers may inspect it with errors.Is/errors.As (see the
// exported sentinel errors and IsTemporary).
type PaymentProcessor interface {
	Process(ctx context.Context, payment Payment) error
}

// ProcessorFunc adapts an ordinary function to the PaymentProcessor interface,
// which is convenient for defining the core operation and for tests.
type ProcessorFunc func(ctx context.Context, payment Payment) error

// Process calls f(ctx, payment).
func (f ProcessorFunc) Process(ctx context.Context, payment Payment) error {
	return f(ctx, payment)
}
