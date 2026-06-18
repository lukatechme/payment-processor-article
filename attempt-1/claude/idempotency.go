package payment

import (
	"context"
	"sync"
	"time"
)

// Status is the lifecycle state of an idempotency record.
type Status int

const (
	// StatusInProgress means a Process call has claimed the key and is charging.
	StatusInProgress Status = iota
	// StatusSucceeded means the payment was charged successfully (terminal).
	StatusSucceeded
	// StatusFailed means the payment was permanently declined (terminal).
	StatusFailed
)

// Record is the persisted outcome of processing a payment.
type Record struct {
	Status    Status
	ChargeRef string        // provider charge reference, set when StatusSucceeded
	Decline   *DeclineError // decline detail, set when StatusFailed
	UpdatedAt time.Time
}

// IdempotencyStore records the outcome of processing a payment, keyed by the
// payment ID, so a payment is never charged more than once.
//
// Implementations MUST be safe for concurrent use and MUST make Begin atomic:
// for a given key, only one caller may ever hold the in-progress claim at a
// time. This is what turns "at least once" delivery into "exactly once"
// charging.
type IdempotencyStore interface {
	// Begin attempts to claim key for processing. When claimed is true the
	// caller owns the claim and must eventually call Finish or Release. When
	// claimed is false, rec holds the existing record the caller must honour
	// (a terminal outcome to replay, or a live in-progress claim held elsewhere).
	Begin(ctx context.Context, key string) (rec Record, claimed bool, err error)

	// Finish records a terminal outcome (StatusSucceeded or StatusFailed) for a
	// key the caller previously claimed.
	Finish(ctx context.Context, key string, rec Record) error

	// Release abandons an in-progress claim without recording a terminal
	// outcome, leaving the key free to be retried.
	Release(ctx context.Context, key string) error
}

// MemoryStore is an in-memory IdempotencyStore suitable for tests, single-node
// deployments, and as a reference implementation. Multi-node deployments should
// back the same interface with a shared datastore (e.g. Postgres or Redis),
// using a conditional insert/update to keep Begin atomic across nodes.
type MemoryStore struct {
	mu       sync.Mutex
	records  map[string]Record
	now      func() time.Time
	claimTTL time.Duration
}

// MemoryStoreOption configures a MemoryStore.
type MemoryStoreOption func(*MemoryStore)

// WithClaimTTL sets how long an in-progress claim is honoured before it is
// treated as stale (e.g. the owning process crashed mid-charge) and may be
// re-claimed. A non-positive ttl disables stale-claim recovery. Default: 5m.
func WithClaimTTL(ttl time.Duration) MemoryStoreOption {
	return func(s *MemoryStore) { s.claimTTL = ttl }
}

// withClock overrides the time source; used by tests for determinism.
func withClock(now func() time.Time) MemoryStoreOption {
	return func(s *MemoryStore) { s.now = now }
}

// NewMemoryStore creates an empty in-memory store.
func NewMemoryStore(opts ...MemoryStoreOption) *MemoryStore {
	s := &MemoryStore{
		records:  make(map[string]Record),
		now:      time.Now,
		claimTTL: 5 * time.Minute,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *MemoryStore) Begin(_ context.Context, key string) (Record, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if rec, ok := s.records[key]; ok {
		// Terminal records and live claims are honoured as-is.
		if rec.Status != StatusInProgress {
			return rec, false, nil
		}
		if s.claimTTL <= 0 || s.now().Sub(rec.UpdatedAt) < s.claimTTL {
			return rec, false, nil
		}
		// Stale claim: the previous owner never finished. Fall through to
		// re-claim it so the payment is not stuck forever.
	}

	claim := Record{Status: StatusInProgress, UpdatedAt: s.now()}
	s.records[key] = claim
	return claim, true, nil
}

func (s *MemoryStore) Finish(_ context.Context, key string, rec Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec.UpdatedAt = s.now()
	s.records[key] = rec
	return nil
}

func (s *MemoryStore) Release(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec, ok := s.records[key]; ok && rec.Status == StatusInProgress {
		delete(s.records, key)
	}
	return nil
}
