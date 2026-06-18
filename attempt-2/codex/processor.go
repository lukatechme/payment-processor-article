package payment

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

const MaxAttempts = 3

type paymentState int

const (
	paymentInProgress paymentState = iota + 1
	paymentProcessed
)

// Processor validates payments, prevents duplicate processing, retries
// temporary failures, and records an audit entry for each operation attempt.
type Processor struct {
	operation PaymentOperation
	audit     AuditLog

	mu     sync.Mutex
	states map[string]paymentState
}

func NewProcessor(operation PaymentOperation, audit AuditLog) *Processor {
	if audit == nil {
		audit = nopAuditLog{}
	}

	return &Processor{
		operation: operation,
		audit:     audit,
		states:    make(map[string]paymentState),
	}
}

func (p *Processor) Process(ctx context.Context, payment Payment) error {
	if ctx == nil {
		ctx = context.Background()
	}

	if strings.TrimSpace(payment.ID) == "" {
		return ErrMissingPaymentID
	}

	if payment.AmountCents <= 0 {
		return fmt.Errorf("%w: got %d", ErrInvalidPaymentAmount, payment.AmountCents)
	}

	if p.operation == nil {
		return ErrMissingOperation
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if err := p.reserve(payment.ID); err != nil {
		return err
	}

	processed := false
	defer func() {
		if !processed {
			p.release(payment.ID)
		}
	}()

	var lastErr error
	for attempt := 1; attempt <= MaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}

		err := p.operation.Charge(ctx, payment)
		p.recordAttempt(ctx, payment, attempt, err)

		if err == nil {
			p.markProcessed(payment.ID)
			processed = true
			return nil
		}

		lastErr = err
		if !IsTemporary(err) {
			return err
		}
	}

	return lastErr
}

func (p *Processor) reserve(paymentID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.states == nil {
		p.states = make(map[string]paymentState)
	}

	switch p.states[paymentID] {
	case paymentProcessed:
		return fmt.Errorf("%w: %s", ErrAlreadyProcessed, paymentID)
	case paymentInProgress:
		return fmt.Errorf("%w: %s", ErrPaymentInProgress, paymentID)
	default:
		p.states[paymentID] = paymentInProgress
		return nil
	}
}

func (p *Processor) release(paymentID string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.states[paymentID] == paymentInProgress {
		delete(p.states, paymentID)
	}
}

func (p *Processor) markProcessed(paymentID string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.states[paymentID] = paymentProcessed
}

func (p *Processor) recordAttempt(ctx context.Context, payment Payment, attempt int, err error) {
	audit := p.audit
	if audit == nil {
		audit = nopAuditLog{}
	}

	entry := AuditEntry{
		PaymentID:   payment.ID,
		AmountCents: payment.AmountCents,
		Attempt:     attempt,
		Succeeded:   err == nil,
		At:          time.Now().UTC(),
	}
	if err != nil {
		entry.Error = err.Error()
	}

	audit.Record(ctx, entry)
}
