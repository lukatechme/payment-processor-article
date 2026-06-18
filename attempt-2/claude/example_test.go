package payment_test

import (
	"context"
	"errors"
	"fmt"

	"github.com/lukatechme/payment"
)

// Example demonstrates the four behaviors of the module: validation,
// duplicate protection, retry on temporary errors, and auditing.
func Example() {
	// A gateway that fails temporarily once, then succeeds.
	attempts := 0
	gateway := payment.GatewayFunc(func(_ context.Context, _ payment.Payment) error {
		attempts++
		if attempts == 1 {
			return payment.Temporary(errors.New("network blip"))
		}
		return nil
	})

	audit := payment.NewInMemoryAuditLog()
	proc, _ := payment.NewProcessor(gateway, payment.NewInMemoryStore(), audit)

	pay := payment.Payment{ID: "order-42", AmountCents: 2500}

	// 1 & 3: validation passes, the temporary failure is retried, then succeeds.
	fmt.Println("first:", proc.Process(context.Background(), pay))

	// 2: the same ID is not charged again.
	fmt.Println("again:", errors.Is(proc.Process(context.Background(), pay), payment.ErrAlreadyProcessed))

	// validation: a non-positive amount is rejected.
	bad := payment.Payment{ID: "order-43", AmountCents: 0}
	fmt.Println("bad:", errors.Is(proc.Process(context.Background(), bad), payment.ErrInvalidAmount))

	// 4: every attempt was audited.
	fmt.Println("audit entries:", len(audit.Entries()))

	// Output:
	// first: <nil>
	// again: true
	// bad: true
	// audit entries: 4
}
