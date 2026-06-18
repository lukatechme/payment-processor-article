package payment

import "context"

// Charge is the result of a successful gateway charge.
type Charge struct {
	// Reference is the provider-side identifier for the charge, used downstream
	// for reconciliation and refunds.
	Reference string
}

// Gateway performs the actual movement of money against an external payment
// provider (PSP, card network, bank). It is the only component in the module
// that talks to the outside world, which keeps the Processor pure and easy to
// test with a fake.
//
// Implementations should classify their failures so the Processor can react
// correctly:
//
//   - return a *DeclineError for permanent declines (recorded as terminal);
//   - return a *TransientError for retryable failures known not to have charged
//     (the claim is released for a clean retry);
//   - return any other error for unknown / ambiguous outcomes (the claim is
//     retained to avoid a double charge).
//
// Implementations SHOULD treat Payment.ID as the provider-side idempotency key.
// This makes even ambiguous retries safe end-to-end: replaying a charge the
// provider already applied returns the original result instead of charging again.
type Gateway interface {
	Charge(ctx context.Context, payment Payment) (Charge, error)
}
