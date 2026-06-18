package payment

import (
	"context"
	"sync"
)

// Store records which payments have already been processed successfully. It is
// the mechanism behind duplicate protection. Implementations must be safe for
// concurrent use. A real deployment would back this with a database or a
// distributed cache; [InMemoryStore] is provided for tests and single-process
// use.
type Store interface {
	// IsProcessed reports whether the payment with the given ID has already
	// been marked processed.
	IsProcessed(ctx context.Context, id string) (bool, error)
	// MarkProcessed records the payment ID as processed.
	MarkProcessed(ctx context.Context, id string) error
}

// InMemoryStore is a goroutine-safe, in-memory [Store].
type InMemoryStore struct {
	mu        sync.RWMutex
	processed map[string]struct{}
}

// NewInMemoryStore returns an empty [InMemoryStore].
func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{processed: make(map[string]struct{})}
}

// IsProcessed implements [Store].
func (s *InMemoryStore) IsProcessed(_ context.Context, id string) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.processed[id]
	return ok, nil
}

// MarkProcessed implements [Store].
func (s *InMemoryStore) MarkProcessed(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.processed[id] = struct{}{}
	return nil
}

// keyedMutex hands out one mutex per key so that work for a given key is
// serialized while work for different keys runs concurrently. It lets the
// processor make "check-then-charge-then-mark" atomic per payment ID without
// serializing unrelated payments.
type keyedMutex struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func newKeyedMutex() *keyedMutex {
	return &keyedMutex{locks: make(map[string]*sync.Mutex)}
}

// lock acquires the mutex for key and returns a function that releases it.
func (k *keyedMutex) lock(key string) func() {
	k.mu.Lock()
	m, ok := k.locks[key]
	if !ok {
		m = &sync.Mutex{}
		k.locks[key] = m
	}
	k.mu.Unlock()

	m.Lock()
	return m.Unlock
}
