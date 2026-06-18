package payment

import (
	"context"
	"fmt"
)

// Validate is a middleware that rejects malformed payments before they reach
// any downstream layer. It enforces the two invariants every other layer relies
// on:
//
//   - a non-empty ID (the idempotency and audit key), and
//   - a strictly positive amount.
//
// On the first failed check it returns a wrapped ErrEmptyID or ErrInvalidAmount
// and does not call next, so the core operation never sees an invalid payment.
func Validate(next PaymentProcessor) PaymentProcessor {
	return ProcessorFunc(func(ctx context.Context, p Payment) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if p.ID == "" {
			return ErrEmptyID
		}
		if p.AmountCents <= 0 {
			return fmt.Errorf("%w: %d", ErrInvalidAmount, p.AmountCents)
		}
		return next.Process(ctx, p)
	})
}
