package payment

import "context"

// Middleware wraps one processor with additional behavior.
type Middleware func(PaymentProcessor) PaymentProcessor

// NewProcessor composes the operation with the supplied middleware.
// Middleware is applied left to right: NewProcessor(base, A, B) is A(B(base)).
func NewProcessor(operation PaymentProcessor, middleware ...Middleware) PaymentProcessor {
	return Chain(operation, middleware...)
}

// NewDefaultProcessor returns the production-oriented order:
// validation, duplicate protection, retry, audit, operation.
//
// In this order, audit entries are written for each real operation attempt,
// including retries, while invalid and duplicate payments are rejected before
// any payment attempt is made.
func NewDefaultProcessor(operation PaymentProcessor, store DuplicateStore, audit AuditLogger) PaymentProcessor {
	return Chain(
		operation,
		Validation(),
		DuplicateProtection(store),
		Retry(3),
		Audit(audit),
	)
}

// Chain composes middleware around base.
func Chain(base PaymentProcessor, middleware ...Middleware) PaymentProcessor {
	processor := normalizeProcessor(base)

	for i := len(middleware) - 1; i >= 0; i-- {
		if middleware[i] == nil {
			continue
		}

		processor = normalizeProcessor(middleware[i](processor))
	}

	return processor
}

func normalizeProcessor(processor PaymentProcessor) PaymentProcessor {
	if processor != nil {
		return processor
	}

	return ProcessorFunc(func(context.Context, Payment) error {
		return ErrNilProcessor
	})
}
