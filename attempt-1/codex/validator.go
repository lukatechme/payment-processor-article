package paymentprocessor

import "strings"

// Validator checks whether a payment is processable.
type Validator interface {
	Validate(payment Payment) error
}

// ValidatorFunc adapts a function into a Validator.
type ValidatorFunc func(payment Payment) error

// Validate implements Validator.
func (f ValidatorFunc) Validate(payment Payment) error {
	return f(payment)
}

// DefaultValidator applies the module's baseline payment rules.
type DefaultValidator struct{}

// Validate implements Validator.
func (DefaultValidator) Validate(payment Payment) error {
	var problems []FieldError

	if strings.TrimSpace(payment.ID) == "" {
		problems = append(problems, FieldError{
			Field:  "ID",
			Reason: "must not be empty",
		})
	}

	if payment.AmountCents <= 0 {
		problems = append(problems, FieldError{
			Field:  "AmountCents",
			Reason: "must be greater than zero",
		})
	}

	if len(problems) > 0 {
		return ValidationError{Problems: problems}
	}

	return nil
}
