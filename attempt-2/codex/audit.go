package payment

import (
	"context"
	"sync"
	"time"
)

// AuditLog receives one entry for each underlying payment operation attempt.
type AuditLog interface {
	Record(ctx context.Context, entry AuditEntry)
}

// AuditEntry describes one payment operation attempt.
type AuditEntry struct {
	PaymentID   string
	AmountCents int64
	Attempt     int
	Succeeded   bool
	Error       string
	At          time.Time
}

type nopAuditLog struct{}

func (nopAuditLog) Record(context.Context, AuditEntry) {}

// MemoryAuditLog is a thread-safe in-memory audit log suitable for tests.
type MemoryAuditLog struct {
	mu      sync.Mutex
	entries []AuditEntry
}

func NewMemoryAuditLog() *MemoryAuditLog {
	return &MemoryAuditLog{}
}

func (l *MemoryAuditLog) Record(_ context.Context, entry AuditEntry) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.entries = append(l.entries, entry)
}

func (l *MemoryAuditLog) Entries() []AuditEntry {
	l.mu.Lock()
	defer l.mu.Unlock()

	entries := make([]AuditEntry, len(l.entries))
	copy(entries, l.entries)
	return entries
}
