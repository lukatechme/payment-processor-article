package payment

import (
	"fmt"
	"strings"
)

// Currency is an ISO 4217 alphabetic currency code such as "USD" or "EUR".
type Currency string

// String returns the canonical upper-case representation of the currency.
func (c Currency) String() string {
	return strings.ToUpper(string(c))
}

// Payment describes a single payment to be processed.
//
// AmountCents is expressed in the currency's minor units (e.g. cents for USD).
// Using an integer rather than a float avoids the rounding errors that make
// floating-point unsuitable for money.
type Payment struct {
	// ID uniquely identifies the payment. It doubles as the idempotency key, so
	// the same ID must always refer to the same logical payment. Two different
	// charges must never share an ID.
	ID string

	// AmountCents is the amount to charge, in minor currency units. Must be > 0.
	AmountCents int64

	// Currency is the ISO 4217 code the amount is denominated in.
	Currency Currency
}

// String implements fmt.Stringer with a compact, log-friendly representation.
func (p Payment) String() string {
	return fmt.Sprintf("Payment(id=%q, amount=%d, currency=%s)", p.ID, p.AmountCents, p.Currency)
}
