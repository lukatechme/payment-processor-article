package payment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestValidationRejectsNonPositiveAmount(t *testing.T) {
	called := false
	processor := Chain(
		ProcessorFunc(func(context.Context, Payment) error {
			called = true
			return nil
		}),
		Validation(),
	)

	err := processor.Process(context.Background(), Payment{ID: "pay_1", AmountCents: 0})
	if !errors.Is(err, ErrInvalidPaymentAmount) {
		t.Fatalf("expected invalid amount error, got %v", err)
	}
	if called {
		t.Fatal("underlying operation was called for an invalid payment")
	}
}

func TestDuplicateProtectionRejectsAlreadyProcessedPayment(t *testing.T) {
	calls := 0
	processor := Chain(
		ProcessorFunc(func(context.Context, Payment) error {
			calls++
			return nil
		}),
		DuplicateProtection(NewInMemoryDuplicateStore()),
	)

	payment := Payment{ID: "pay_1", AmountCents: 100}
	if err := processor.Process(context.Background(), payment); err != nil {
		t.Fatalf("first processing failed: %v", err)
	}

	err := processor.Process(context.Background(), payment)
	if !errors.Is(err, ErrAlreadyProcessed) {
		t.Fatalf("expected already processed error, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected underlying operation to be called once, got %d", calls)
	}
}

func TestDuplicateProtectionReleasesFailedPayment(t *testing.T) {
	firstErr := errors.New("gateway declined")
	calls := 0
	processor := Chain(
		ProcessorFunc(func(context.Context, Payment) error {
			calls++
			if calls == 1 {
				return firstErr
			}
			return nil
		}),
		DuplicateProtection(NewInMemoryDuplicateStore()),
	)

	payment := Payment{ID: "pay_1", AmountCents: 100}
	if err := processor.Process(context.Background(), payment); !errors.Is(err, firstErr) {
		t.Fatalf("expected first error, got %v", err)
	}
	if err := processor.Process(context.Background(), payment); err != nil {
		t.Fatalf("second processing failed: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected two underlying calls, got %d", calls)
	}
}

func TestDuplicateProtectionRejectsInFlightDuplicate(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	processor := Chain(
		ProcessorFunc(func(context.Context, Payment) error {
			close(entered)
			<-release
			return nil
		}),
		DuplicateProtection(NewInMemoryDuplicateStore()),
	)

	payment := Payment{ID: "pay_1", AmountCents: 100}
	go func() {
		done <- processor.Process(context.Background(), payment)
	}()

	<-entered
	err := processor.Process(context.Background(), payment)
	if !errors.Is(err, ErrAlreadyProcessing) {
		t.Fatalf("expected in-flight duplicate error, got %v", err)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first processing failed: %v", err)
	}
}

func TestRetryRetriesTemporaryFailures(t *testing.T) {
	calls := 0
	processor := Chain(
		ProcessorFunc(func(ctx context.Context, _ Payment) error {
			calls++
			if AttemptNumber(ctx) != calls {
				t.Fatalf("expected attempt %d in context, got %d", calls, AttemptNumber(ctx))
			}
			if calls < 3 {
				return fmt.Errorf("network unavailable: %w", ErrTemporary)
			}
			return nil
		}),
		Retry(3),
	)

	err := processor.Process(context.Background(), Payment{ID: "pay_1", AmountCents: 100})
	if err != nil {
		t.Fatalf("expected success after retries, got %v", err)
	}
	if calls != 3 {
		t.Fatalf("expected three calls, got %d", calls)
	}
}

func TestRetryDoesNotRetryPermanentFailure(t *testing.T) {
	permanentErr := errors.New("card declined")
	calls := 0
	processor := Chain(
		ProcessorFunc(func(context.Context, Payment) error {
			calls++
			return permanentErr
		}),
		Retry(3),
	)

	err := processor.Process(context.Background(), Payment{ID: "pay_1", AmountCents: 100})
	if !errors.Is(err, permanentErr) {
		t.Fatalf("expected permanent error, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected one call, got %d", calls)
	}
}

func TestRetryStopsWhenContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	processor := Chain(
		ProcessorFunc(func(context.Context, Payment) error {
			calls++
			cancel()
			return fmt.Errorf("network unavailable: %w", ErrTemporary)
		}),
		Retry(3),
	)

	err := processor.Process(ctx, Payment{ID: "pay_1", AmountCents: 100})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected one call before cancellation, got %d", calls)
	}
}

func TestAuditLogsEachRetryAttempt(t *testing.T) {
	audit := NewInMemoryAuditLogger()
	clock := func() time.Time {
		return time.Date(2026, 6, 18, 12, 0, 0, 0, time.UTC)
	}
	calls := 0
	processor := Chain(
		ProcessorFunc(func(context.Context, Payment) error {
			calls++
			if calls < 3 {
				return fmt.Errorf("gateway timeout: %w", ErrTemporary)
			}
			return nil
		}),
		Retry(3),
		AuditWithOptions(AuditOptions{Logger: audit, Now: clock}),
	)

	err := processor.Process(context.Background(), Payment{ID: "pay_1", AmountCents: 100})
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}

	entries := audit.Entries()
	if len(entries) != 3 {
		t.Fatalf("expected three audit entries, got %d", len(entries))
	}

	for i, entry := range entries {
		wantAttempt := i + 1
		if entry.PaymentID != "pay_1" {
			t.Fatalf("entry %d payment id = %q", i, entry.PaymentID)
		}
		if entry.AmountCents != 100 {
			t.Fatalf("entry %d amount = %d", i, entry.AmountCents)
		}
		if entry.Attempt != wantAttempt {
			t.Fatalf("entry %d attempt = %d, want %d", i, entry.Attempt, wantAttempt)
		}
		if !entry.Timestamp.Equal(clock()) {
			t.Fatalf("entry %d timestamp = %s", i, entry.Timestamp)
		}
	}

	if entries[0].Success || entries[1].Success {
		t.Fatal("first two audit entries should be failures")
	}
	if !strings.Contains(entries[0].Error, "gateway timeout") {
		t.Fatalf("first entry did not include error information: %q", entries[0].Error)
	}
	if !entries[2].Success || entries[2].Error != "" {
		t.Fatalf("last entry should be successful without error, got %+v", entries[2])
	}
}

func TestNewDefaultProcessorComposesRequiredFeatures(t *testing.T) {
	audit := NewInMemoryAuditLogger()
	calls := 0
	processor := NewDefaultProcessor(
		ProcessorFunc(func(context.Context, Payment) error {
			calls++
			if calls == 1 {
				return fmt.Errorf("network unavailable: %w", ErrTemporary)
			}
			return nil
		}),
		NewInMemoryDuplicateStore(),
		audit,
	)

	payment := Payment{ID: "pay_1", AmountCents: 100}
	if err := processor.Process(context.Background(), payment); err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if err := processor.Process(context.Background(), payment); !errors.Is(err, ErrAlreadyProcessed) {
		t.Fatalf("expected duplicate error, got %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected two attempts from retry, got %d", calls)
	}
	if entries := audit.Entries(); len(entries) != 2 {
		t.Fatalf("expected two audit entries, got %d", len(entries))
	}
}
