package payment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"
)

func TestExponentialBackoff(t *testing.T) {
	b := ExponentialBackoff(50*time.Millisecond, 400*time.Millisecond)
	want := []time.Duration{
		50 * time.Millisecond,  // attempt 1
		100 * time.Millisecond, // attempt 2
		200 * time.Millisecond, // attempt 3
		400 * time.Millisecond, // attempt 4
		400 * time.Millisecond, // attempt 5: capped
		400 * time.Millisecond, // attempt 6: capped
	}
	for i, w := range want {
		if got := b(i + 1); got != w {
			t.Errorf("attempt %d: want %v, got %v", i+1, w, got)
		}
	}
}

func TestConstantBackoff(t *testing.T) {
	b := ConstantBackoff(75 * time.Millisecond)
	for _, attempt := range []int{1, 2, 3, 10} {
		if got := b(attempt); got != 75*time.Millisecond {
			t.Errorf("attempt %d: want 75ms, got %v", attempt, got)
		}
	}
}

func TestTemporaryError_ErrorString(t *testing.T) {
	err := Temporary(errors.New("boom"))
	if err.Error() != "boom" {
		t.Fatalf("want %q, got %q", "boom", err.Error())
	}
}

func TestSlogAuditLog_RecordsStructured(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	log := SlogAuditLog{Logger: logger}

	log.Record(context.Background(), AuditEntry{
		PaymentID: "p-1", AmountCents: 4200, Attempt: 1, Success: true,
	})
	log.Record(context.Background(), AuditEntry{
		PaymentID: "p-2", AmountCents: 99, Attempt: 2, Success: false, Err: errors.New("declined"),
	})

	dec := json.NewDecoder(bytes.NewReader(buf.Bytes()))
	var lines []map[string]any
	for dec.More() {
		var m map[string]any
		if err := dec.Decode(&m); err != nil {
			t.Fatalf("decode: %v", err)
		}
		lines = append(lines, m)
	}
	if len(lines) != 2 {
		t.Fatalf("want 2 log lines, got %d", len(lines))
	}
	if lines[0]["success"] != true || lines[0]["payment_id"] != "p-1" {
		t.Errorf("unexpected success line: %v", lines[0])
	}
	if lines[0]["level"] != "INFO" {
		t.Errorf("success should log at INFO, got %v", lines[0]["level"])
	}
	if lines[1]["level"] != "ERROR" || lines[1]["error"] != "declined" {
		t.Errorf("failure should log at ERROR with error field, got %v", lines[1])
	}
}

func TestSlogAuditLog_NilLoggerUsesDefault(t *testing.T) {
	// Should not panic with a nil logger; it falls back to slog.Default.
	SlogAuditLog{}.Record(context.Background(), AuditEntry{PaymentID: "p", Attempt: 1, Success: true})
}

// failingStore returns an error from its lookup, to exercise the dedup error path.
type failingStore struct{ err error }

func (s failingStore) IsProcessed(context.Context, string) (bool, error) { return false, s.err }
func (s failingStore) MarkProcessed(context.Context, string) error       { return s.err }

func TestDedup_PropagatesStoreLookupError(t *testing.T) {
	sentinel := errors.New("db down")
	core := &countingProcessor{}
	p := New(core, WithDedup(failingStore{err: sentinel}))

	err := p.Process(context.Background(), okPayment())
	if !errors.Is(err, sentinel) {
		t.Fatalf("want store error propagated, got %v", err)
	}
	if got := core.calls.Load(); got != 0 {
		t.Fatalf("core must not run when lookup fails, got %d", got)
	}
}
