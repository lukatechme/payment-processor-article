package payment

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
)

// PaymentProcessor is the core operation the module is built around: it drives a
// payment to a terminal state — charged or permanently declined — exactly once.
type PaymentProcessor interface {
	Process(ctx context.Context, payment Payment) error
}

// Processor is the default PaymentProcessor. It is safe for concurrent use.
//
// Its responsibilities are deliberately narrow: validate the input, enforce
// exactly-once semantics through an IdempotencyStore, delegate the actual charge
// to a Gateway, and record the outcome. It holds no provider-specific logic and
// never performs I/O itself.
type Processor struct {
	gateway Gateway
	store   IdempotencyStore
	logger  *slog.Logger
}

// Option configures a Processor.
type Option func(*Processor)

// WithLogger sets the structured logger. By default the Processor is silent.
func WithLogger(logger *slog.Logger) Option {
	return func(p *Processor) {
		if logger != nil {
			p.logger = logger
		}
	}
}

// NewProcessor builds a Processor. It returns an error when a required
// dependency is missing, so misconfiguration fails loudly at startup rather
// than at the first payment.
func NewProcessor(gateway Gateway, store IdempotencyStore, opts ...Option) (*Processor, error) {
	if gateway == nil {
		return nil, errors.New("payment: gateway must not be nil")
	}
	if store == nil {
		return nil, errors.New("payment: idempotency store must not be nil")
	}
	p := &Processor{
		gateway: gateway,
		store:   store,
		logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	for _, opt := range opts {
		opt(p)
	}
	return p, nil
}

// Process validates, de-duplicates, and charges a payment. It is safe to call
// repeatedly with the same payment: one that already succeeded returns nil, and
// one that was permanently declined returns the original decline, neither
// contacting the gateway again.
//
// A non-nil error wraps one of the package sentinels so callers can branch with
// errors.Is:
//
//   - ErrInvalidPayment — permanent; the input is malformed.
//   - ErrDeclined       — terminal; the gateway refused the charge.
//   - ErrInProgress     — transient; another call holds the claim, retry later.
//   - ErrGateway        — transient; the charge was not confirmed, safe to retry.
func (p *Processor) Process(ctx context.Context, payment Payment) error {
	if err := payment.Validate(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("payment %s: %w", payment.ID, err)
	}

	log := p.logger.With(slog.String("payment_id", payment.ID))

	rec, claimed, err := p.store.Begin(ctx, payment.ID)
	if err != nil {
		return fmt.Errorf("payment %s: claim idempotency key: %w", payment.ID, err)
	}
	if !claimed {
		return p.replay(ctx, log, payment, rec)
	}

	log.InfoContext(ctx, "charging payment",
		slog.Int64("amount_cents", payment.AmountCents),
		slog.String("currency", payment.Currency.String()),
	)

	charge, err := p.gateway.Charge(ctx, payment)
	if err != nil {
		return p.handleChargeError(ctx, log, payment, err)
	}

	if err := p.store.Finish(ctx, payment.ID, Record{Status: StatusSucceeded, ChargeRef: charge.Reference}); err != nil {
		// The charge succeeded but recording it failed. Surface the error so the
		// outcome can be reconciled, and keep the claim rather than releasing it.
		log.ErrorContext(ctx, "charge applied but recording outcome failed",
			slog.String("charge_ref", charge.Reference), slog.Any("error", err))
		return fmt.Errorf("payment %s: record success: %w", payment.ID, err)
	}

	log.InfoContext(ctx, "payment charged", slog.String("charge_ref", charge.Reference))
	return nil
}

// replay returns the outcome of an earlier attempt without charging again.
func (p *Processor) replay(ctx context.Context, log *slog.Logger, payment Payment, rec Record) error {
	switch rec.Status {
	case StatusSucceeded:
		log.InfoContext(ctx, "payment already processed; returning cached success",
			slog.String("charge_ref", rec.ChargeRef))
		return nil
	case StatusFailed:
		log.InfoContext(ctx, "payment already declined; returning cached decline")
		if rec.Decline != nil {
			return fmt.Errorf("payment %s: %w", payment.ID, rec.Decline)
		}
		return fmt.Errorf("payment %s: %w", payment.ID, ErrDeclined)
	default: // StatusInProgress
		return fmt.Errorf("payment %s: %w", payment.ID, ErrInProgress)
	}
}

// handleChargeError maps a gateway failure onto the correct idempotency
// bookkeeping and sentinel error.
func (p *Processor) handleChargeError(ctx context.Context, log *slog.Logger, payment Payment, gwErr error) error {
	var decline *DeclineError
	switch {
	case errors.As(gwErr, &decline):
		// Permanent decline: record it so replays are consistent and cheap.
		if err := p.store.Finish(ctx, payment.ID, Record{Status: StatusFailed, Decline: decline}); err != nil {
			log.ErrorContext(ctx, "failed to record decline", slog.Any("error", err))
			return fmt.Errorf("payment %s: record decline: %w", payment.ID, err)
		}
		log.InfoContext(ctx, "payment declined", slog.String("decline_code", decline.Code))
		return fmt.Errorf("payment %s: %w", payment.ID, decline)

	case isTransient(gwErr):
		// Retryable and known not applied: free the key for a clean retry.
		if err := p.store.Release(ctx, payment.ID); err != nil {
			log.ErrorContext(ctx, "failed to release claim after transient error", slog.Any("error", err))
		}
		log.WarnContext(ctx, "transient gateway error; payment not charged", slog.Any("error", gwErr))
		return fmt.Errorf("payment %s: %w", payment.ID, gwErr)

	default:
		// Unknown / ambiguous outcome (including context cancellation): the
		// charge may or may not have been applied. Keep the claim to avoid a
		// double charge; it becomes recoverable once the claim TTL elapses.
		log.ErrorContext(ctx, "ambiguous gateway error; retaining claim", slog.Any("error", gwErr))
		return fmt.Errorf("payment %s: %w: %v", payment.ID, ErrGateway, gwErr)
	}
}
