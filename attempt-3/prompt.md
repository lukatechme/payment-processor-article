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

## Requirements

Create a working implementation that supports the following behavior:

### 1. Payment validation

A payment must not be processed if its amount is less than or equal to zero.

In that case, `Process` should return an error.

### 2. Duplicate protection

The same payment must not be processed twice.

If a payment with the same `Payment.ID` has already been successfully processed, the next call with the same ID should not call the underlying payment operation again.

It should return a clear error or a well-defined result indicating that the payment has already been processed.

### 3. Retry on temporary failures

If the underlying payment operation returns a temporary error, the system should retry the operation.

Requirements:

* retry up to 3 times in total;
* stop immediately if the operation succeeds;
* do not retry non-temporary errors;
* return the final error if all retry attempts fail.

You can define temporary errors in any reasonable way, for example:

```go
type TemporaryError interface {
    error
    Temporary() bool
}
```

or by using `errors.Is` with a sentinel error.

### 4. Audit log

Every payment processing attempt must be written to an audit log.

The audit log should include at least:

* payment ID;
* attempt number;
* whether the attempt succeeded or failed;
* error information if the attempt failed.

The audit log can be implemented as an interface, in-memory collector, logger, or another testable abstraction.

### 5. Independent features

Validation, duplicate protection, retry behavior, and audit logging should be possible to enable or disable independently.

The main payment operation itself must not need to be changed when these rules are added, removed, or reordered.

### 6. Context support

The implementation should respect `context.Context`.

If the context is cancelled, the processing should stop and return the context error.


Technical Expectations:
* We expect production ready code
* Use idiomatic Go.
* Keep responsibilities separated.
* Avoid duplicating the same rule logic in multiple places.
* Prefer small interfaces where they make the design clearer.