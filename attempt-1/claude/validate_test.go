package payment

import (
	"errors"
	"strings"
	"testing"
)

func TestPaymentValidate(t *testing.T) {
	valid := Payment{ID: "pay_1", AmountCents: 100, Currency: "USD"}

	tests := []struct {
		name      string
		payment   Payment
		wantValid bool
		wantField string // substring expected in the error, when invalid
	}{
		{"valid", valid, true, ""},
		{"empty id", Payment{ID: "", AmountCents: 100, Currency: "USD"}, false, "id"},
		{"zero amount", Payment{ID: "pay_1", AmountCents: 0, Currency: "USD"}, false, "amount_cents"},
		{"negative amount", Payment{ID: "pay_1", AmountCents: -5, Currency: "USD"}, false, "amount_cents"},
		{"amount over max", Payment{ID: "pay_1", AmountCents: MaxAmountCents + 1, Currency: "USD"}, false, "amount_cents"},
		{"amount at max", Payment{ID: "pay_1", AmountCents: MaxAmountCents, Currency: "USD"}, true, ""},
		{"short currency", Payment{ID: "pay_1", AmountCents: 100, Currency: "US"}, false, "currency"},
		{"lowercase currency", Payment{ID: "pay_1", AmountCents: 100, Currency: "usd"}, false, "currency"},
		{"empty currency", Payment{ID: "pay_1", AmountCents: 100, Currency: ""}, false, "currency"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.payment.Validate()
			if tc.wantValid {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("Validate() = nil, want error")
			}
			if !errors.Is(err, ErrInvalidPayment) {
				t.Errorf("errors.Is(err, ErrInvalidPayment) = false, want true (err=%v)", err)
			}
			if !strings.Contains(err.Error(), tc.wantField) {
				t.Errorf("error %q does not mention field %q", err, tc.wantField)
			}
		})
	}
}

func TestPaymentValidateReportsAllFields(t *testing.T) {
	err := Payment{ID: "", AmountCents: 0, Currency: "x"}.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want error")
	}
	for _, field := range []string{"id", "amount_cents", "currency"} {
		if !strings.Contains(err.Error(), field) {
			t.Errorf("error %q does not mention %q", err, field)
		}
	}
}
