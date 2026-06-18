package payment

import (
	"errors"
	"fmt"
)

// MaxAmountCents is a defensive upper bound on a single payment amount. It
// guards against obviously-wrong inputs (integer overflow, a value that forgot
// to convert to minor units) rather than encoding a business limit.
const MaxAmountCents int64 = 100_000_000_000 // 1,000,000,000.00 in minor units

// fieldError is a single field-level validation failure. It reports itself as
// ErrInvalidPayment via errors.Is so callers can branch on the category without
// caring about the specific field.
type fieldError struct {
	Field   string
	Message string
}

func (e *fieldError) Error() string {
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

func (e *fieldError) Is(target error) bool {
	return target == ErrInvalidPayment
}

// Validate is the single source of truth for what makes a payment well-formed.
// Every structural rule lives here, so it is never duplicated across the
// processor, gateways, or callers.
//
// It returns nil for a valid payment, or an error satisfying
// errors.Is(err, ErrInvalidPayment) otherwise. When several fields are invalid
// all failures are reported together via errors.Join.
func (p Payment) Validate() error {
	var errs []error

	if p.ID == "" {
		errs = append(errs, &fieldError{"id", "must not be empty"})
	}

	switch {
	case p.AmountCents <= 0:
		errs = append(errs, &fieldError{"amount_cents", "must be greater than zero"})
	case p.AmountCents > MaxAmountCents:
		errs = append(errs, &fieldError{"amount_cents", fmt.Sprintf("must not exceed %d", MaxAmountCents)})
	}

	if err := validateCurrency(p.Currency); err != nil {
		errs = append(errs, err)
	}

	return errors.Join(errs...)
}

func validateCurrency(c Currency) error {
	s := string(c)
	if len(s) != 3 {
		return &fieldError{"currency", "must be a 3-letter ISO 4217 code"}
	}
	for _, r := range s {
		if r < 'A' || r > 'Z' {
			return &fieldError{"currency", "must be 3 upper-case letters"}
		}
	}
	return nil
}
