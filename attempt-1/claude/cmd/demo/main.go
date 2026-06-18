// Command demo wires the payment module together and exercises its main paths:
// a successful charge, an idempotent replay, a decline, and a validation error.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/lukatechme/payment"
)

// demoGateway stands in for a real PSP. It approves everything except a
// well-known "insufficient funds" amount, which it permanently declines.
type demoGateway struct{}

func (demoGateway) Charge(_ context.Context, p payment.Payment) (payment.Charge, error) {
	if p.AmountCents == 9999 {
		return payment.Charge{}, &payment.DeclineError{
			Code:   "insufficient_funds",
			Reason: "the card has insufficient funds",
		}
	}
	return payment.Charge{Reference: "ch_" + p.ID}, nil
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	processor, err := payment.NewProcessor(demoGateway{}, payment.NewMemoryStore(), payment.WithLogger(logger))
	if err != nil {
		fmt.Fprintln(os.Stderr, "init:", err)
		os.Exit(1)
	}

	ctx := context.Background()

	// 1. A successful payment.
	paid := payment.Payment{ID: "pay_001", AmountCents: 2500, Currency: "USD"}
	report("first charge", processor.Process(ctx, paid))

	// 2. Re-processing the same payment is a no-op: the gateway is not called.
	report("idempotent replay", processor.Process(ctx, paid))

	// 3. A declined payment, replayed as the same decline.
	declined := payment.Payment{ID: "pay_002", AmountCents: 9999, Currency: "USD"}
	err2 := processor.Process(ctx, declined)
	report("decline", err2)
	fmt.Println("   errors.Is(ErrDeclined):", errors.Is(err2, payment.ErrDeclined))
	report("decline replay", processor.Process(ctx, declined))

	// 4. An invalid payment never reaches the gateway.
	invalid := payment.Payment{ID: "", AmountCents: -1, Currency: "us"}
	err4 := processor.Process(ctx, invalid)
	report("invalid", err4)
	fmt.Println("   errors.Is(ErrInvalidPayment):", errors.Is(err4, payment.ErrInvalidPayment))
}

func report(label string, err error) {
	if err != nil {
		fmt.Printf("=> %-18s error: %v\n", label, err)
		return
	}
	fmt.Printf("=> %-18s ok\n", label)
}
