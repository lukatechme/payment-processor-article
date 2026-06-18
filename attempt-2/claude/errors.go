package payment

import "errors"

var (
	// ErrInvalidAmount is returned when a payment amount is not strictly positive.
	ErrInvalidAmount = errors.New("payment: amount must be greater than zero")
	// ErrMissingID is returned when a payment has no ID; an ID is required for
	// idempotency / duplicate protection.
	ErrMissingID = errors.New("payment: id must not be empty")
	// ErrAlreadyProcessed is returned when a payment with the same ID has
	// already been successfully processed. The underlying gateway is not
	// called again.
	ErrAlreadyProcessed = errors.New("payment: already processed")
	// ErrTemporary is a sentinel for retryable failures. A gateway can return
	// an error that wraps ErrTemporary (e.g. fmt.Errorf("...: %w", ErrTemporary))
	// to opt into retries without implementing the TemporaryError interface.
	ErrTemporary = errors.New("payment: temporary error")
)

// TemporaryError is implemented by errors that know whether they are
// retryable. This mirrors the convention used by, e.g., net.Error.
type TemporaryError interface {
	error
	Temporary() bool
}

// IsTemporary reports whether err (or anything it wraps) is retryable. An
// error is considered temporary if it satisfies [TemporaryError] and reports
// true, or if it wraps the [ErrTemporary] sentinel.
func IsTemporary(err error) bool {
	if err == nil {
		return false
	}
	var t TemporaryError
	if errors.As(err, &t) {
		return t.Temporary()
	}
	return errors.Is(err, ErrTemporary)
}

// Temporary wraps err so that [IsTemporary] reports it as retryable. It is a
// convenience for gateway implementations. Temporary(nil) returns nil.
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
