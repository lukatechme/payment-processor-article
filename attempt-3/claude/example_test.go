package payment_test

import (
	"context"
	"errors"
	"fmt"

	payment "github.com/example/payment"
)

// Example shows assembling a full pipeline and processing a payment that fails
// once with a temporary error before succeeding, then rejecting a duplicate.
func Example() {
	// The core operation: a fake gateway that fails the first attempt with a
	// temporary error and succeeds afterwards. This is the only thing that
	// changes between deployments — the cross-cutting rules are added around it.
	attempts := 0
	gateway := payment.ProcessorFunc(func(_ context.Context, p payment.Payment) error {
		attempts++
		if attempts == 1 {
			return payment.Temporary(errors.New("gateway timeout"))
		}
		fmt.Printf("charged %s: %d cents\n", p.ID, p.AmountCents)
		return nil
	})

	store := payment.NewMemoryStore()
	processor := payment.New(gateway,
		payment.WithValidation(),
		payment.WithDedup(store),
		payment.WithRetry(3, payment.NoBackoff),
		payment.WithAudit(payment.SlogAuditLog{}), // structured logs to slog.Default
	)

	p := payment.Payment{ID: "order-42", AmountCents: 4200}

	// First submission: retried once, then succeeds.
	if err := processor.Process(context.Background(), p); err != nil {
		fmt.Println("unexpected:", err)
	}

	// Second submission of the same ID: rejected as a duplicate.
	err := processor.Process(context.Background(), p)
	fmt.Println("duplicate rejected:", errors.Is(err, payment.ErrAlreadyProcessed))

	// Output:
	// charged order-42: 4200 cents
	// duplicate rejected: true
}
