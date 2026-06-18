package payment

import (
	"context"
	"fmt"
	"sync"
)

// Store records which payments have already been processed successfully. It is
// the persistence boundary for duplicate protection: the in-memory
// implementation here is suitable for a single process, while a production
// deployment would back it with a database or a key-value store offering the
// same semantics.
//
// Implementations must be safe for concurrent use.
type Store interface {
	// IsProcessed reports whether the payment with the given ID has already
	// been processed successfully.
	IsProcessed(ctx context.Context, id string) (bool, error)

	// MarkProcessed records that the payment with the given ID has been
	// processed successfully. Marking an already-marked ID is a no-op.
	MarkProcessed(ctx context.Context, id string) error
}

// DedupProtection returns a middleware that ensures a payment is processed at
// most once. Before delegating to next it checks the store; if the ID is
// already recorded it returns a wrapped ErrAlreadyProcessed without calling
// next. Only on a successful Process does it record the ID, so a payment that
// fails (including after exhausting retries) can be safely re-submitted later.
//
// Calls for the same ID are serialised by a per-ID lock so that two concurrent
// submissions of the same payment cannot both slip past the check-then-act
// window and reach the core operation.
func DedupProtection(store Store) Middleware {
	locks := newKeyedMutex()
	return func(next PaymentProcessor) PaymentProcessor {
		return ProcessorFunc(func(ctx context.Context, p Payment) error {
			if err := ctx.Err(); err != nil {
				return err
			}

			unlock := locks.lock(p.ID)
			defer unlock()

			processed, err := store.IsProcessed(ctx, p.ID)
			if err != nil {
				return fmt.Errorf("payment: dedup lookup for %q: %w", p.ID, err)
			}
			if processed {
				return fmt.Errorf("%w: %s", ErrAlreadyProcessed, p.ID)
			}

			if err := next.Process(ctx, p); err != nil {
				return err
			}

			if err := store.MarkProcessed(ctx, p.ID); err != nil {
				return fmt.Errorf("payment: dedup mark for %q: %w", p.ID, err)
			}
			return nil
		})
	}
}

// MemoryStore is a concurrency-safe, in-memory Store. The zero value is not
// usable; construct it with NewMemoryStore.
type MemoryStore struct {
	mu   sync.RWMutex
	seen map[string]struct{}
}

// NewMemoryStore returns an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{seen: make(map[string]struct{})}
}

// IsProcessed reports whether id has been marked processed.
func (s *MemoryStore) IsProcessed(_ context.Context, id string) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.seen[id]
	return ok, nil
}

// MarkProcessed records id as processed.
func (s *MemoryStore) MarkProcessed(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen[id] = struct{}{}
	return nil
}

// keyedMutex provides a separate mutex per key, so that operations on different
// keys never contend. Entries are reference-counted and removed once no caller
// holds or waits on them, keeping memory bounded by in-flight keys rather than
// by the number of distinct keys ever seen.
type keyedMutex struct {
	mu    sync.Mutex
	locks map[string]*refMutex
}

type refMutex struct {
	mu  sync.Mutex
	ref int
}

func newKeyedMutex() *keyedMutex {
	return &keyedMutex{locks: make(map[string]*refMutex)}
}

// lock acquires the mutex for key and returns a function that releases it.
func (k *keyedMutex) lock(key string) func() {
	k.mu.Lock()
	rm := k.locks[key]
	if rm == nil {
		rm = &refMutex{}
		k.locks[key] = rm
	}
	rm.ref++
	k.mu.Unlock()

	rm.mu.Lock()

	return func() {
		rm.mu.Unlock()
		k.mu.Lock()
		rm.ref--
		if rm.ref == 0 {
			delete(k.locks, key)
		}
		k.mu.Unlock()
	}
}
