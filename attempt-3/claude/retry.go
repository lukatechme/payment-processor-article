package payment

import (
	"context"
	"time"
)

// DefaultMaxAttempts is the total number of attempts used when a non-positive
// value is passed to Retry.
const DefaultMaxAttempts = 3

// BackoffFunc returns how long to wait before the given attempt number's retry.
// attempt is the number of the attempt that just failed (1-based), so the first
// wait is BackoffFunc(1). Returning a value <= 0 retries immediately.
type BackoffFunc func(attempt int) time.Duration

// NoBackoff retries immediately. It is the default when Retry is given a nil
// BackoffFunc and is convenient for tests.
func NoBackoff(int) time.Duration { return 0 }

// ConstantBackoff waits a fixed duration between attempts.
func ConstantBackoff(d time.Duration) BackoffFunc {
	return func(int) time.Duration { return d }
}

// ExponentialBackoff doubles the wait each attempt, starting at base and capped
// at max. With base=50ms it yields 50ms, 100ms, 200ms, ... up to max.
func ExponentialBackoff(base, max time.Duration) BackoffFunc {
	return func(attempt int) time.Duration {
		d := base
		for i := 1; i < attempt && d < max; i++ {
			d *= 2
		}
		if d > max {
			return max
		}
		return d
	}
}

// Retry returns a middleware that retries the wrapped operation on temporary
// failures, up to maxAttempts in total (a non-positive maxAttempts defaults to
// DefaultMaxAttempts). It:
//
//   - stops and returns nil as soon as an attempt succeeds;
//   - retries only errors for which IsTemporary reports true;
//   - returns a non-temporary error immediately, without further attempts;
//   - returns the last error once all attempts are exhausted.
//
// Between attempts it waits according to backoff (nil means NoBackoff). The
// wait, and the gaps between attempts, honour ctx: if ctx is cancelled the
// middleware stops and returns ctx.Err().
//
// The current attempt number is placed in the context passed downstream and can
// be read with AttemptFromContext; this is how the audit middleware records the
// attempt number without being coupled to retry.
func Retry(maxAttempts int, backoff BackoffFunc) Middleware {
	if maxAttempts <= 0 {
		maxAttempts = DefaultMaxAttempts
	}
	if backoff == nil {
		backoff = NoBackoff
	}

	return func(next PaymentProcessor) PaymentProcessor {
		return ProcessorFunc(func(ctx context.Context, p Payment) error {
			var err error
			for attempt := 1; attempt <= maxAttempts; attempt++ {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return ctxErr
				}

				err = next.Process(withAttempt(ctx, attempt), p)
				if err == nil {
					return nil
				}
				if !IsTemporary(err) {
					return err
				}
				if attempt == maxAttempts {
					break
				}
				if waitErr := sleep(ctx, backoff(attempt)); waitErr != nil {
					return waitErr
				}
			}
			return err
		})
	}
}

// sleep waits for d or until ctx is done, returning ctx.Err() if ctx is done
// first. A non-positive d returns immediately.
func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// attemptKey is an unexported context key type, avoiding collisions with keys
// defined in other packages.
type attemptKey struct{}

func withAttempt(ctx context.Context, attempt int) context.Context {
	return context.WithValue(ctx, attemptKey{}, attempt)
}

// AttemptFromContext returns the current attempt number (1-based) carried by
// ctx. When no attempt is set — for example when the retry middleware is
// disabled — it returns 1, since the work is still being attempted once.
func AttemptFromContext(ctx context.Context) int {
	if n, ok := ctx.Value(attemptKey{}).(int); ok {
		return n
	}
	return 1
}
