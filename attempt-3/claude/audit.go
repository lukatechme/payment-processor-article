package payment

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// AuditEntry is a single record of a payment processing attempt.
type AuditEntry struct {
	// PaymentID is the ID of the payment that was attempted.
	PaymentID string
	// AmountCents is the payment amount, recorded for traceability.
	AmountCents int64
	// Attempt is the 1-based attempt number (see AttemptFromContext).
	Attempt int
	// Success reports whether this attempt succeeded.
	Success bool
	// Err is the error from this attempt, or nil on success.
	Err error
	// Time is when the attempt completed.
	Time time.Time
}

// AuditLog receives a record for every payment processing attempt. Recording
// must not alter the processing outcome, so Record returns no error; an
// implementation that can fail (e.g. a remote sink) should handle and log its
// own failures internally. Implementations must be safe for concurrent use.
type AuditLog interface {
	Record(ctx context.Context, entry AuditEntry)
}

// Audit returns a middleware that records every attempt to log. It wraps next,
// times the call, and emits one AuditEntry per attempt — including the attempt
// number, the success flag and the error on failure. Place it inside the retry
// middleware (as New does) to get one entry per attempt; place it outside to
// get a single entry for the overall outcome.
//
// The processing result is always passed through unchanged.
func Audit(log AuditLog) Middleware {
	return func(next PaymentProcessor) PaymentProcessor {
		return ProcessorFunc(func(ctx context.Context, p Payment) error {
			err := next.Process(ctx, p)
			log.Record(ctx, AuditEntry{
				PaymentID:   p.ID,
				AmountCents: p.AmountCents,
				Attempt:     AttemptFromContext(ctx),
				Success:     err == nil,
				Err:         err,
				Time:        time.Now(),
			})
			return err
		})
	}
}

// MemoryAuditLog is a concurrency-safe AuditLog that collects entries in memory.
// It is primarily intended for tests and local inspection. The zero value is
// ready to use, but NewMemoryAuditLog reads more clearly.
type MemoryAuditLog struct {
	mu      sync.Mutex
	entries []AuditEntry
}

// NewMemoryAuditLog returns an empty in-memory audit log.
func NewMemoryAuditLog() *MemoryAuditLog { return &MemoryAuditLog{} }

// Record appends entry to the log.
func (l *MemoryAuditLog) Record(_ context.Context, entry AuditEntry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, entry)
}

// Entries returns a copy of the recorded entries in insertion order, safe to
// read while other goroutines continue recording.
func (l *MemoryAuditLog) Entries() []AuditEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]AuditEntry, len(l.entries))
	copy(out, l.entries)
	return out
}

// SlogAuditLog is an AuditLog that writes structured records to a slog.Logger,
// suitable for production. A nil logger falls back to slog.Default.
type SlogAuditLog struct {
	Logger *slog.Logger
}

// Record writes entry as a structured log line, at error level on failure and
// info level on success.
func (l SlogAuditLog) Record(ctx context.Context, entry AuditEntry) {
	logger := l.Logger
	if logger == nil {
		logger = slog.Default()
	}
	attrs := []any{
		slog.String("payment_id", entry.PaymentID),
		slog.Int64("amount_cents", entry.AmountCents),
		slog.Int("attempt", entry.Attempt),
		slog.Bool("success", entry.Success),
	}
	if entry.Err != nil {
		attrs = append(attrs, slog.String("error", entry.Err.Error()))
		logger.LogAttrs(ctx, slog.LevelError, "payment attempt failed", toAttrs(attrs)...)
		return
	}
	logger.LogAttrs(ctx, slog.LevelInfo, "payment attempt succeeded", toAttrs(attrs)...)
}

func toAttrs(kv []any) []slog.Attr {
	attrs := make([]slog.Attr, 0, len(kv))
	for _, v := range kv {
		if a, ok := v.(slog.Attr); ok {
			attrs = append(attrs, a)
		}
	}
	return attrs
}
