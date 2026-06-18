package payment

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// AuditEntry describes one payment operation attempt.
type AuditEntry struct {
	PaymentID   string
	AmountCents int64
	Attempt     int
	Success     bool
	Error       string
	Timestamp   time.Time
}

// AuditLogger records payment operation attempts.
type AuditLogger interface {
	LogPaymentAttempt(ctx context.Context, entry AuditEntry) error
}

// AuditLoggerFunc adapts a function into an AuditLogger.
type AuditLoggerFunc func(ctx context.Context, entry AuditEntry) error

// LogPaymentAttempt implements AuditLogger.
func (f AuditLoggerFunc) LogPaymentAttempt(ctx context.Context, entry AuditEntry) error {
	if f == nil {
		return ErrNilAuditLogger
	}

	return f(normalizeContext(ctx), entry)
}

// AuditOptions controls audit logging behavior.
type AuditOptions struct {
	Logger AuditLogger
	Now    func() time.Time
}

// Audit enables audit logging for each operation attempt that reaches it.
func Audit(logger AuditLogger) Middleware {
	return AuditWithOptions(AuditOptions{Logger: logger})
}

// AuditWithOptions enables audit logging with a custom clock.
func AuditWithOptions(options AuditOptions) Middleware {
	if options.Now == nil {
		options.Now = time.Now
	}

	return func(next PaymentProcessor) PaymentProcessor {
		next = normalizeProcessor(next)

		return ProcessorFunc(func(ctx context.Context, payment Payment) error {
			ctx = normalizeContext(ctx)
			if options.Logger == nil {
				return ErrNilAuditLogger
			}

			err := next.Process(ctx, payment)
			entry := AuditEntry{
				PaymentID:   payment.ID,
				AmountCents: payment.AmountCents,
				Attempt:     AttemptNumber(ctx),
				Success:     err == nil,
				Timestamp:   options.Now(),
			}
			if err != nil {
				entry.Error = err.Error()
			}

			auditErr := options.Logger.LogPaymentAttempt(context.WithoutCancel(ctx), entry)
			if err != nil && auditErr != nil {
				return errors.Join(err, fmt.Errorf("audit log: %w", auditErr))
			}
			if err != nil {
				return err
			}
			if auditErr != nil {
				return fmt.Errorf("audit log: %w", auditErr)
			}

			return nil
		})
	}
}

// InMemoryAuditLogger is a thread-safe in-memory AuditLogger.
type InMemoryAuditLogger struct {
	mu      sync.Mutex
	entries []AuditEntry
}

// NewInMemoryAuditLogger creates an empty in-memory audit logger.
func NewInMemoryAuditLogger() *InMemoryAuditLogger {
	return &InMemoryAuditLogger{}
}

// LogPaymentAttempt records entry in memory.
func (l *InMemoryAuditLogger) LogPaymentAttempt(_ context.Context, entry AuditEntry) error {
	if l == nil {
		return ErrNilAuditLogger
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.entries = append(l.entries, entry)
	return nil
}

// Entries returns a snapshot of the recorded entries.
func (l *InMemoryAuditLogger) Entries() []AuditEntry {
	if l == nil {
		return nil
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	entries := make([]AuditEntry, len(l.entries))
	copy(entries, l.entries)
	return entries
}
