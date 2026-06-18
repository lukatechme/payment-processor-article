// Package payment provides a small, production-oriented payment processing
// module built around a single operation: charging a Payment exactly once.
//
// The design separates four concerns behind small interfaces:
//
//   - Payment + Validate — the domain model and the single source of truth for
//     what makes a payment well-formed.
//   - Gateway — the only component that talks to an external provider (PSP, card
//     network, bank). Everything else is pure and trivially testable.
//   - IdempotencyStore — guarantees a payment is charged at most once, even
//     under retries, concurrent callers, or process crashes.
//   - Processor — orchestrates validate -> claim -> charge -> record and maps
//     failures onto a small set of sentinel errors.
//
// The central guarantee is idempotency: calling Process repeatedly with the same
// Payment.ID never results in more than one charge. A previously successful
// payment replays as success without contacting the gateway; a permanently
// declined one replays as the same decline.
//
// Errors returned by Process wrap one of the package sentinels (ErrInvalidPayment,
// ErrDeclined, ErrInProgress, ErrGateway) so callers can branch with errors.Is
// to drive retry and alerting decisions.
package payment
