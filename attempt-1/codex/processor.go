package paymentprocessor

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

const defaultFinalizeTimeout = 5 * time.Second

// Processor coordinates validation, idempotency, and the external gateway.
type Processor struct {
	gateway         Gateway
	store           PaymentStore
	validator       Validator
	finalizeTimeout time.Duration

	mu      sync.RWMutex
	stopped bool
}

// Option customizes a Processor.
type Option func(*Processor) error

// WithValidator overrides the default validator.
func WithValidator(validator Validator) Option {
	return func(processor *Processor) error {
		if validator == nil {
			return DependencyError{Name: "validator"}
		}

		processor.validator = validator
		return nil
	}
}

// WithFinalizeTimeout sets the maximum time allowed for final state writes.
func WithFinalizeTimeout(timeout time.Duration) Option {
	return func(processor *Processor) error {
		if timeout <= 0 {
			return fmt.Errorf("finalize timeout must be positive")
		}

		processor.finalizeTimeout = timeout
		return nil
	}
}

// NewProcessor builds a payment processor from explicit infrastructure.
func NewProcessor(gateway Gateway, store PaymentStore, options ...Option) (*Processor, error) {
	if gateway == nil {
		return nil, DependencyError{Name: "gateway"}
	}

	if store == nil {
		return nil, DependencyError{Name: "store"}
	}

	processor := &Processor{
		gateway:         gateway,
		store:           store,
		validator:       DefaultValidator{},
		finalizeTimeout: defaultFinalizeTimeout,
	}

	for _, option := range options {
		if option == nil {
			return nil, DependencyError{Name: "option"}
		}

		if err := option(processor); err != nil {
			return nil, err
		}
	}

	return processor, nil
}

// Process validates and charges a payment exactly once for a given payment ID.
func (p *Processor) Process(ctx context.Context, payment Payment) error {
	if p == nil {
		return DependencyError{Name: "processor"}
	}

	if ctx == nil {
		return ErrNilContext
	}

	if err := p.ensureRunning(); err != nil {
		return err
	}

	if err := p.validator.Validate(payment); err != nil {
		return err
	}

	reservation, err := p.store.Reserve(ctx, payment)
	if err != nil {
		return err
	}

	if reservation.AlreadyProcessed {
		return nil
	}

	receipt, err := p.gateway.Charge(ctx, ChargeRequest{
		Payment:        payment,
		IdempotencyKey: payment.ID,
	})
	if err != nil {
		finalizeCtx, cancel := p.finalizeContext(ctx)
		defer cancel()

		if markErr := p.store.MarkFailed(finalizeCtx, payment.ID, err); markErr != nil {
			return errors.Join(err, fmt.Errorf("mark payment failed: %w", markErr))
		}

		return err
	}

	finalizeCtx, cancel := p.finalizeContext(ctx)
	defer cancel()

	if err := p.store.MarkSucceeded(finalizeCtx, payment.ID, receipt); err != nil {
		return fmt.Errorf("mark payment succeeded: %w", err)
	}

	return nil
}

func (p *Processor) finalizeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), p.finalizeTimeout)
}

// Stop prevents the processor from accepting new work.
func (p *Processor) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.stopped = true
}

func (p *Processor) ensureRunning() error {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if p.stopped {
		return ErrProcessorStopped
	}

	return nil
}
