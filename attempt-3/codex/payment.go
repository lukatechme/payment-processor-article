package payment

import "context"

// Payment is the minimum domain model required by the processor.
type Payment struct {
	ID          string
	AmountCents int64
}

// PaymentProcessor processes one payment request.
type PaymentProcessor interface {
	Process(ctx context.Context, payment Payment) error
}

// ProcessorFunc adapts a function into a PaymentProcessor.
type ProcessorFunc func(ctx context.Context, payment Payment) error

// Process implements PaymentProcessor.
func (f ProcessorFunc) Process(ctx context.Context, payment Payment) error {
	if f == nil {
		return ErrNilProcessor
	}

	return f(normalizeContext(ctx), payment)
}

func normalizeContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}

	return ctx
}

type attemptNumberKey struct{}

func withAttemptNumber(ctx context.Context, attempt int) context.Context {
	if attempt < 1 {
		attempt = 1
	}

	return context.WithValue(normalizeContext(ctx), attemptNumberKey{}, attempt)
}

// AttemptNumber returns the retry attempt number stored in ctx.
// It returns 1 when retry middleware is not in use.
func AttemptNumber(ctx context.Context) int {
	attempt, _ := normalizeContext(ctx).Value(attemptNumberKey{}).(int)
	if attempt < 1 {
		return 1
	}

	return attempt
}
