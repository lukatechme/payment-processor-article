package payment

import (
	"context"
	"fmt"
)

// Validator validates a payment before it reaches the operation.
type Validator interface {
	Validate(payment Payment) error
}

// ValidatorFunc adapts a function into a Validator.
type ValidatorFunc func(payment Payment) error

// Validate implements Validator.
func (f ValidatorFunc) Validate(payment Payment) error {
	if f == nil {
		return nil
	}

	return f(payment)
}

// ValidatePayment enforces the base domain validation rule.
func ValidatePayment(payment Payment) error {
	if payment.AmountCents <= 0 {
		return fmt.Errorf("%w: amount must be greater than zero", ErrInvalidPaymentAmount)
	}

	return nil
}

// Validation enables the base payment validation rules.
func Validation() Middleware {
	return ValidationWith(ValidatorFunc(ValidatePayment))
}

// ValidationWith enables custom validation.
func ValidationWith(validator Validator) Middleware {
	return func(next PaymentProcessor) PaymentProcessor {
		next = normalizeProcessor(next)

		return ProcessorFunc(func(ctx context.Context, payment Payment) error {
			ctx = normalizeContext(ctx)
			if err := ctx.Err(); err != nil {
				return err
			}

			if validator != nil {
				if err := validator.Validate(payment); err != nil {
					return err
				}
			}

			return next.Process(ctx, payment)
		})
	}
}
