package paymentprocessor

import (
	"context"
	"time"
)

// PaymentProcessor is the public processing contract required by the prompt.
type PaymentProcessor interface {
	Process(ctx context.Context, payment Payment) error
}

// Payment describes the minimum information needed to process a payment.
type Payment struct {
	ID          string
	AmountCents int64
}

// Receipt describes a successfully completed payment attempt.
type Receipt struct {
	TransactionID string
	ProcessedAt   time.Time
}

// ChargeRequest is sent to the external payment boundary.
type ChargeRequest struct {
	Payment        Payment
	IdempotencyKey string
}

// Gateway charges a payment through an external payment provider.
type Gateway interface {
	Charge(ctx context.Context, request ChargeRequest) (Receipt, error)
}

// GatewayFunc adapts a function into a Gateway.
type GatewayFunc func(ctx context.Context, request ChargeRequest) (Receipt, error)

// Charge implements Gateway.
func (f GatewayFunc) Charge(ctx context.Context, request ChargeRequest) (Receipt, error) {
	return f(ctx, request)
}
