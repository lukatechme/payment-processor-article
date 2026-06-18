package payment

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

func TestProcessRejectsNonPositiveAmount(t *testing.T) {
	t.Parallel()

	var calls int
	audit := NewMemoryAuditLog()
	processor := NewProcessor(PaymentOperationFunc(func(context.Context, Payment) error {
		calls++
		return nil
	}), audit)

	err := processor.Process(context.Background(), Payment{ID: "pay-1", AmountCents: 0})
	if !errors.Is(err, ErrInvalidPaymentAmount) {
		t.Fatalf("expected invalid amount error, got %v", err)
	}

	err = processor.Process(context.Background(), Payment{ID: "pay-2", AmountCents: -100})
	if !errors.Is(err, ErrInvalidPaymentAmount) {
		t.Fatalf("expected invalid amount error, got %v", err)
	}

	if calls != 0 {
		t.Fatalf("operation called %d times; want 0", calls)
	}

	if entries := audit.Entries(); len(entries) != 0 {
		t.Fatalf("audit entries = %d; want 0", len(entries))
	}
}

func TestProcessPreventsDuplicateAfterSuccess(t *testing.T) {
	t.Parallel()

	var calls int
	audit := NewMemoryAuditLog()
	processor := NewProcessor(PaymentOperationFunc(func(context.Context, Payment) error {
		calls++
		return nil
	}), audit)

	payment := Payment{ID: "pay-1", AmountCents: 500}
	if err := processor.Process(context.Background(), payment); err != nil {
		t.Fatalf("first process failed: %v", err)
	}

	err := processor.Process(context.Background(), payment)
	if !errors.Is(err, ErrAlreadyProcessed) {
		t.Fatalf("expected already processed error, got %v", err)
	}

	if calls != 1 {
		t.Fatalf("operation called %d times; want 1", calls)
	}

	entries := audit.Entries()
	if len(entries) != 1 {
		t.Fatalf("audit entries = %d; want 1", len(entries))
	}
	if !entries[0].Succeeded || entries[0].Attempt != 1 || entries[0].PaymentID != payment.ID {
		t.Fatalf("unexpected audit entry: %+v", entries[0])
	}
}

func TestProcessRetriesTemporaryErrors(t *testing.T) {
	t.Parallel()

	var calls int
	audit := NewMemoryAuditLog()
	processor := NewProcessor(PaymentOperationFunc(func(context.Context, Payment) error {
		calls++
		if calls < 3 {
			return NewTemporaryError(fmt.Errorf("temporary failure %d", calls))
		}
		return nil
	}), audit)

	err := processor.Process(context.Background(), Payment{ID: "pay-1", AmountCents: 500})
	if err != nil {
		t.Fatalf("process failed: %v", err)
	}

	if calls != MaxAttempts {
		t.Fatalf("operation called %d times; want %d", calls, MaxAttempts)
	}

	entries := audit.Entries()
	if len(entries) != MaxAttempts {
		t.Fatalf("audit entries = %d; want %d", len(entries), MaxAttempts)
	}

	for i, entry := range entries {
		wantAttempt := i + 1
		if entry.Attempt != wantAttempt {
			t.Fatalf("entry %d attempt = %d; want %d", i, entry.Attempt, wantAttempt)
		}
	}

	if entries[0].Succeeded || entries[0].Error == "" {
		t.Fatalf("first audit entry should be failed with error: %+v", entries[0])
	}
	if entries[1].Succeeded || entries[1].Error == "" {
		t.Fatalf("second audit entry should be failed with error: %+v", entries[1])
	}
	if !entries[2].Succeeded || entries[2].Error != "" {
		t.Fatalf("third audit entry should be successful: %+v", entries[2])
	}
}

func TestProcessDoesNotRetryPermanentError(t *testing.T) {
	t.Parallel()

	permanentErr := errors.New("card declined")
	var calls int
	audit := NewMemoryAuditLog()
	processor := NewProcessor(PaymentOperationFunc(func(context.Context, Payment) error {
		calls++
		return permanentErr
	}), audit)

	err := processor.Process(context.Background(), Payment{ID: "pay-1", AmountCents: 500})
	if !errors.Is(err, permanentErr) {
		t.Fatalf("expected permanent error, got %v", err)
	}

	if calls != 1 {
		t.Fatalf("operation called %d times; want 1", calls)
	}

	entries := audit.Entries()
	if len(entries) != 1 {
		t.Fatalf("audit entries = %d; want 1", len(entries))
	}
	if entries[0].Succeeded || entries[0].Error != permanentErr.Error() {
		t.Fatalf("unexpected audit entry: %+v", entries[0])
	}
}

func TestProcessReturnsFinalTemporaryErrorAfterMaxAttempts(t *testing.T) {
	t.Parallel()

	var calls int
	audit := NewMemoryAuditLog()
	processor := NewProcessor(PaymentOperationFunc(func(context.Context, Payment) error {
		calls++
		return NewTemporaryError(fmt.Errorf("temporary failure %d", calls))
	}), audit)

	err := processor.Process(context.Background(), Payment{ID: "pay-1", AmountCents: 500})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if err.Error() != "temporary failure 3" {
		t.Fatalf("final error = %q; want %q", err.Error(), "temporary failure 3")
	}

	if calls != MaxAttempts {
		t.Fatalf("operation called %d times; want %d", calls, MaxAttempts)
	}

	entries := audit.Entries()
	if len(entries) != MaxAttempts {
		t.Fatalf("audit entries = %d; want %d", len(entries), MaxAttempts)
	}
	for _, entry := range entries {
		if entry.Succeeded || entry.Error == "" {
			t.Fatalf("audit entry should be failed with error: %+v", entry)
		}
	}
}

func TestProcessPreventsConcurrentDuplicate(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	var startOnce sync.Once

	processor := NewProcessor(PaymentOperationFunc(func(context.Context, Payment) error {
		calls.Add(1)
		startOnce.Do(func() {
			close(started)
		})
		<-release
		return nil
	}), NewMemoryAuditLog())

	payment := Payment{ID: "pay-1", AmountCents: 500}
	firstErr := make(chan error, 1)
	go func() {
		firstErr <- processor.Process(context.Background(), payment)
	}()

	<-started

	err := processor.Process(context.Background(), payment)
	if !errors.Is(err, ErrPaymentInProgress) {
		t.Fatalf("expected in-progress error, got %v", err)
	}

	close(release)
	if err := <-firstErr; err != nil {
		t.Fatalf("first process failed: %v", err)
	}

	err = processor.Process(context.Background(), payment)
	if !errors.Is(err, ErrAlreadyProcessed) {
		t.Fatalf("expected already processed error, got %v", err)
	}

	if got := calls.Load(); got != 1 {
		t.Fatalf("operation called %d times; want 1", got)
	}
}
