package payment

// Middleware wraps a PaymentProcessor with additional behaviour and returns the
// wrapped processor. Middlewares are the unit of composition for the pipeline:
// validation, duplicate protection, retries and audit logging are all just
// middlewares, so they can be added, removed or reordered independently and the
// core operation never has to change.
type Middleware func(next PaymentProcessor) PaymentProcessor

// Chain wraps core with the given middlewares and returns the resulting
// processor. The first middleware is the outermost layer (it runs first on the
// way in and last on the way out); the last middleware sits closest to core.
//
//	Chain(core, A, B, C) // == A(B(C(core)))
//
// Chain is the low-level building block; use it directly when you need precise
// control over ordering. For the common case, prefer New.
func Chain(core PaymentProcessor, middlewares ...Middleware) PaymentProcessor {
	// Apply in reverse so the first listed middleware ends up outermost.
	for i := len(middlewares) - 1; i >= 0; i-- {
		core = middlewares[i](core)
	}
	return core
}
