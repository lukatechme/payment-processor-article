package payment

import "errors"

// Sentinel errors returned by the built-in middlewares. Callers should compare
// against them with errors.Is rather than by string, since they are wrapped
// with additional context (the payment ID, the invalid amount, ...).
var (
	// ErrInvalidAmount is returned by the validation middleware when a payment
	// amount is less than or equal to zero.
	ErrInvalidAmount = errors.New("payment: invalid amount")

	// ErrEmptyID is returned by the validation middleware when a payment has no
	// identifier. An ID is required because it is the idempotency key.
	ErrEmptyID = errors.New("payment: empty id")

	// ErrAlreadyProcessed is returned by the duplicate-protection middleware
	// when a payment with the same ID has already been processed successfully.
	ErrAlreadyProcessed = errors.New("payment: already processed")

	// ErrTemporary is a sentinel that marks an error as a temporary failure
	// that is safe to retry. Wrap it to make any error retryable:
	//
	//	return fmt.Errorf("charge gateway unavailable: %w", payment.ErrTemporary)
	//
	// See also Temporary, which wraps an existing error, and IsTemporary, which
	// the retry middleware uses to decide whether to retry.
	ErrTemporary = errors.New("payment: temporary failure")
)

// IsTemporary reports whether err represents a temporary failure that is safe
// to retry. An error is considered temporary if any error in its chain either:
//
//   - implements interface{ Temporary() bool } and reports true, or
//   - matches the ErrTemporary sentinel via errors.Is.
//
// This lets callers signal retryability in whichever style is most convenient
// without coupling the core operation to this package.
func IsTemporary(err error) bool {
	if err == nil {
		return false
	}
	var t interface{ Temporary() bool }
	if errors.As(err, &t) {
		return t.Temporary()
	}
	return errors.Is(err, ErrTemporary)
}

// Temporary wraps err so that IsTemporary reports it as retryable while
// preserving the original error for errors.Is/errors.As. It returns nil when
// err is nil.
func Temporary(err error) error {
	if err == nil {
		return nil
	}
	return temporaryError{err: err}
}

type temporaryError struct{ err error }

func (e temporaryError) Error() string   { return e.err.Error() }
func (e temporaryError) Unwrap() error   { return e.err }
func (e temporaryError) Temporary() bool { return true }
