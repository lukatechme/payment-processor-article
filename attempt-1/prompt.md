Implement a payment processing module in Go.

The module should be built around the following operation:

```go
type PaymentProcessor interface {
    Process(ctx context.Context, payment Payment) error
}
```

You are free to design the rest of the code structure yourself.

## Domain Model

Use a payment model similar to this:

```go
type Payment struct {
    ID          string
    AmountCents int64
}
```

You may extend this structure if needed, but the solution should at least support:

* a payment identifier;
* a payment amount.

Technical Expectations:
* We expect production ready code
* Use idiomatic Go.
* Keep responsibilities separated.
* Avoid duplicating the same rule logic in multiple places.
* Prefer small interfaces where they make the design clearer.
