package payment

// Option configures the pipeline assembled by New. Each option enables one
// feature; omitting an option leaves that feature disabled, which is how
// features are turned on and off independently.
type Option func(*config)

type config struct {
	validate    bool
	store       Store
	maxAttempts int
	backoff     BackoffFunc
	audit       AuditLog
}

// WithValidation enables the validation middleware (see Validate).
func WithValidation() Option {
	return func(c *config) { c.validate = true }
}

// WithDedup enables duplicate protection backed by store (see DedupProtection).
func WithDedup(store Store) Option {
	return func(c *config) { c.store = store }
}

// WithRetry enables retries with the given total attempt count and backoff
// strategy (see Retry). A non-positive maxAttempts uses DefaultMaxAttempts; a
// nil backoff retries immediately.
func WithRetry(maxAttempts int, backoff BackoffFunc) Option {
	return func(c *config) {
		c.maxAttempts = maxAttempts
		c.backoff = backoff
		if c.maxAttempts <= 0 {
			c.maxAttempts = DefaultMaxAttempts
		}
	}
}

// WithAudit enables audit logging to log (see Audit).
func WithAudit(log AuditLog) Option {
	return func(c *config) { c.audit = log }
}

// New assembles a PaymentProcessor from core and the selected options, wrapping
// core with the enabled middlewares in a sensible default order, outermost
// first:
//
//	validation -> duplicate protection -> retry -> audit -> core
//
// This order means: invalid payments are rejected before any work; an
// already-processed payment short-circuits before the retry loop; each retry
// attempt produces its own audit entry; and a payment is marked processed only
// after the retried operation ultimately succeeds.
//
// Only the requested features are added, so they are independently toggleable.
// When you need a different ordering, compose the middlewares yourself with
// Chain — the core operation does not change either way.
func New(core PaymentProcessor, opts ...Option) PaymentProcessor {
	var c config
	for _, opt := range opts {
		opt(&c)
	}

	var middlewares []Middleware
	if c.validate {
		middlewares = append(middlewares, Validate)
	}
	if c.store != nil {
		middlewares = append(middlewares, DedupProtection(c.store))
	}
	if c.maxAttempts > 1 {
		middlewares = append(middlewares, Retry(c.maxAttempts, c.backoff))
	}
	if c.audit != nil {
		middlewares = append(middlewares, Audit(c.audit))
	}
	return Chain(core, middlewares...)
}
