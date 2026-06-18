package payment

import "errors"

var (
	ErrNilProcessor         = errors.New("payment processor is nil")
	ErrNilAuditLogger       = errors.New("audit logger is nil")
	ErrNilDuplicateStore    = errors.New("duplicate store is nil")
	ErrInvalidPaymentAmount = errors.New("invalid payment amount")
	ErrInvalidPaymentID     = errors.New("invalid payment id")
	ErrAlreadyProcessed     = errors.New("payment already processed")
	ErrAlreadyProcessing    = errors.New("payment already processing")
	ErrTemporary            = errors.New("temporary payment error")
)

// TemporaryError is compatible with the common Temporary() bool pattern.
type TemporaryError interface {
	error
	Temporary() bool
}

// IsTemporary reports whether err should be retried.
func IsTemporary(err error) bool {
	if err == nil {
		return false
	}

	if errors.Is(err, ErrTemporary) {
		return true
	}

	var temporary TemporaryError
	return errors.As(err, &temporary) && temporary.Temporary()
}
