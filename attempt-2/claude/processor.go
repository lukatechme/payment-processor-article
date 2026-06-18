package payment

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// DefaultMaxAttempts is the total number of gateway attempts made for a single
// payment when retries are not configured otherwise.
const DefaultMaxAttempts = 3

// Processor is the default [PaymentProcessor]. It validates payments, enforces
// duplicate protection via a [Store], retries temporary gateway failures, and
// records every attempt to an [AuditLog].
//
// A Processor is safe for concurrent use by multiple goroutines.
type Processor struct {
	gateway     Gateway
	store       Store
	audit       AuditLog
	maxAttempts int
	backoff     func(attempt int) time.Duration
	now         func() time.Time
	locks       *keyedMutex
}

var _ PaymentProcessor = (*Processor)(nil)

// Option configures a [Processor].
type Option func(*Processor)

// WithMaxAttempts sets the total number of gateway attempts (including the
// first). Values < 1 are ignored. Defaults to [DefaultMaxAttempts].
func WithMaxAttempts(n int) Option {
	return func(p *Processor) {
		if n >= 1 {
			p.maxAttempts = n
		}
	}
}

// WithBackoff sets a function returning how long to wait before the retry that
// follows the given (1-based) attempt number. The wait respects context
// cancellation. Defaults to no delay.
func WithBackoff(f func(attempt int) time.Duration) Option {
	return func(p *Processor) {
		if f != nil {
			p.backoff = f
		}
	}
}

// WithClock overrides the time source used for audit timestamps. Useful for
// deterministic tests. Defaults to [time.Now].
func WithClock(now func() time.Time) Option {
	return func(p *Processor) {
		if now != nil {
			p.now = now
		}
	}
}

// NewProcessor builds a [Processor] around gateway. A nil store or audit is
// replaced with an in-memory default. A nil gateway is an error.
func NewProcessor(gateway Gateway, store Store, audit AuditLog, opts ...Option) (*Processor, error) {
	if gateway == nil {
		return nil, errors.New("payment: gateway must not be nil")
	}
	if store == nil {
		store = NewInMemoryStore()
	}
	if audit == nil {
		audit = NewInMemoryAuditLog()
	}
	p := &Processor{
		gateway:     gateway,
		store:       store,
		audit:       audit,
		maxAttempts: DefaultMaxAttempts,
		backoff:     func(int) time.Duration { return 0 },
		now:         time.Now,
		locks:       newKeyedMutex(),
	}
	for _, opt := range opts {
		opt(p)
	}
	return p, nil
}

// Process validates, deduplicates, charges (with retries) and audits a payment.
//
// It returns:
//   - [ErrInvalidAmount] / [ErrMissingID] if the payment is malformed;
//   - [ErrAlreadyProcessed] if a payment with the same ID already succeeded;
//   - the gateway's error (unwrapped) for a non-temporary failure;
//   - a wrapped error reporting the last failure if all retries are exhausted;
//   - nil on success.
func (p *Processor) Process(ctx context.Context, payment Payment) error {
	if err := payment.Validate(); err != nil {
		p.record(payment.ID, 0, err)
		return err
	}

	// Serialize processing per payment ID so two concurrent calls with the
	// same ID cannot both reach the gateway. Different IDs are unaffected.
	unlock := p.locks.lock(payment.ID)
	defer unlock()

	processed, err := p.store.IsProcessed(ctx, payment.ID)
	if err != nil {
		return fmt.Errorf("payment: checking idempotency store: %w", err)
	}
	if processed {
		p.record(payment.ID, 0, ErrAlreadyProcessed)
		return ErrAlreadyProcessed
	}

	var lastErr error
	for attempt := 1; attempt <= p.maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}

		chargeErr := p.gateway.Charge(ctx, payment)
		p.record(payment.ID, attempt, chargeErr)

		if chargeErr == nil {
			if err := p.store.MarkProcessed(ctx, payment.ID); err != nil {
				return fmt.Errorf("payment: charged %s but failed to mark it processed: %w", payment.ID, err)
			}
			return nil
		}

		lastErr = chargeErr

		// Non-temporary errors are final: do not retry.
		if !IsTemporary(chargeErr) {
			return chargeErr
		}

		// Wait before the next attempt (skip the wait after the last one).
		if attempt < p.maxAttempts {
			if err := sleep(ctx, p.backoff(attempt)); err != nil {
				return err
			}
		}
	}

	return fmt.Errorf("payment: %s failed after %d attempts: %w", payment.ID, p.maxAttempts, lastErr)
}

// record writes a single audit entry, deriving Success from err.
func (p *Processor) record(id string, attempt int, err error) {
	p.audit.Record(AuditEntry{
		PaymentID: id,
		Attempt:   attempt,
		Success:   err == nil,
		Err:       err,
		Time:      p.now(),
	})
}

// sleep waits for d, returning early with the context error if ctx is done.
func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
