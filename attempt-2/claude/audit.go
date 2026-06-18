package payment

import (
	"log/slog"
	"sync"
	"time"
)

// AuditEntry is a single record written to an [AuditLog]. Exactly one entry is
// produced per processing step:
//
//   - Attempt == 0 marks a pre-gateway outcome (validation failure or a
//     duplicate that was skipped);
//   - Attempt >= 1 marks an actual call to the [Gateway].
type AuditEntry struct {
	PaymentID string
	Attempt   int
	Success   bool
	// Err holds the failure cause when Success is false; it is nil on success.
	Err  error
	Time time.Time
}

// AuditLog receives a record for every payment processing attempt. Record must
// be safe for concurrent use.
type AuditLog interface {
	Record(entry AuditEntry)
}

// AuditLogFunc adapts an ordinary function to the [AuditLog] interface.
type AuditLogFunc func(entry AuditEntry)

// Record calls f(entry).
func (f AuditLogFunc) Record(entry AuditEntry) { f(entry) }

// InMemoryAuditLog collects audit entries in memory. It is primarily useful
// for tests and inspection.
type InMemoryAuditLog struct {
	mu      sync.Mutex
	entries []AuditEntry
}

// NewInMemoryAuditLog returns an empty [InMemoryAuditLog].
func NewInMemoryAuditLog() *InMemoryAuditLog {
	return &InMemoryAuditLog{}
}

// Record implements [AuditLog].
func (l *InMemoryAuditLog) Record(entry AuditEntry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, entry)
}

// Entries returns a copy of the recorded entries in insertion order.
func (l *InMemoryAuditLog) Entries() []AuditEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]AuditEntry, len(l.entries))
	copy(out, l.entries)
	return out
}

// SlogAuditLog writes audit entries to a [slog.Logger], demonstrating that the
// audit abstraction works equally well as a structured logger.
type SlogAuditLog struct {
	logger *slog.Logger
}

// NewSlogAuditLog returns a [SlogAuditLog]. If logger is nil, [slog.Default] is
// used.
func NewSlogAuditLog(logger *slog.Logger) *SlogAuditLog {
	if logger == nil {
		logger = slog.Default()
	}
	return &SlogAuditLog{logger: logger}
}

// Record implements [AuditLog].
func (l *SlogAuditLog) Record(entry AuditEntry) {
	attrs := []any{
		slog.String("payment_id", entry.PaymentID),
		slog.Int("attempt", entry.Attempt),
		slog.Bool("success", entry.Success),
	}
	if entry.Err != nil {
		attrs = append(attrs, slog.String("error", entry.Err.Error()))
	}
	if entry.Success {
		l.logger.Info("payment attempt", attrs...)
	} else {
		l.logger.Warn("payment attempt", attrs...)
	}
}
