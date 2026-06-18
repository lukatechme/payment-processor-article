package payment

import (
	"errors"
	"fmt"
)

// Sentinel errors returned (wrapped) by the package. Test for them with
// errors.Is to drive retry, replay, and alerting decisions.
var (
	// ErrInvalidPayment indicates the payment failed domain validation. It is a
	// permanent error: retrying the same input will always fail.
	ErrInvalidPayment = errors.New("invalid payment")

	// ErrInProgress indicates another in-flight call already holds the
	// idempotency claim for this payment. The caller may retry later.
	ErrInProgress = errors.New("payment already in progress")

	// ErrDeclined indicates the gateway permanently refused the charge (e.g.
	// insufficient funds). It is terminal: replaying the same payment returns
	// the same decline without contacting the gateway again.
	ErrDeclined = errors.New("payment declined")

	// ErrGateway indicates the charge did not complete successfully and the
	// payment was not confirmed as charged. It may be retried; the idempotency
	// guarantee prevents a double charge.
	ErrGateway = errors.New("payment gateway error")
)

// DeclineError is a permanent decline returned by a Gateway. Wrap declines in
// this type so the processor records them as terminal and replays them
// consistently. It satisfies errors.Is(err, ErrDeclined).
type DeclineError struct {
	Code   string // provider decline code, e.g. "insufficient_funds"
	Reason string // human-readable reason, optional
}

func (e *DeclineError) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("%s: %s (%s)", ErrDeclined, e.Reason, e.Code)
	}
	return fmt.Sprintf("%s (%s)", ErrDeclined, e.Code)
}

// Is reports DeclineError as a kind of ErrDeclined.
func (e *DeclineError) Is(target error) bool {
	return target == ErrDeclined
}

// TransientError is a retryable failure returned by a Gateway (timeouts, 5xx
// responses, connection resets) for which the charge is known not to have been
// applied. The processor abandons its idempotency claim so the payment can be
// retried cleanly. It satisfies errors.Is(err, ErrGateway).
type TransientError struct {
	Err error
}

func (e *TransientError) Error() string {
	return fmt.Sprintf("%s: %v", ErrGateway, e.Err)
}

func (e *TransientError) Unwrap() error { return e.Err }

// Is reports TransientError as a kind of ErrGateway.
func (e *TransientError) Is(target error) bool {
	return target == ErrGateway
}

// isTransient reports whether err is an explicitly retryable gateway failure.
func isTransient(err error) bool {
	var t *TransientError
	return errors.As(err, &t)
}
