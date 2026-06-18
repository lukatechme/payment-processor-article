package payment

import (
	"context"
	"time"
)

const defaultMaxAttempts = 3

// BackoffFunc returns the wait before the next retry.
// attempt is the attempt that just failed.
type BackoffFunc func(attempt int, err error) time.Duration

// RetryOptions controls retry behavior.
type RetryOptions struct {
	MaxAttempts int
	IsTemporary func(error) bool
	Backoff     BackoffFunc
}

// Retry retries temporary failures up to maxAttempts total attempts.
func Retry(maxAttempts int) Middleware {
	return RetryWithOptions(RetryOptions{MaxAttempts: maxAttempts})
}

// RetryWithOptions enables retry behavior with custom classification/backoff.
func RetryWithOptions(options RetryOptions) Middleware {
	if options.MaxAttempts <= 0 {
		options.MaxAttempts = defaultMaxAttempts
	}
	if options.IsTemporary == nil {
		options.IsTemporary = IsTemporary
	}

	return func(next PaymentProcessor) PaymentProcessor {
		next = normalizeProcessor(next)

		return ProcessorFunc(func(ctx context.Context, payment Payment) error {
			ctx = normalizeContext(ctx)

			var lastErr error
			for attempt := 1; attempt <= options.MaxAttempts; attempt++ {
				if err := ctx.Err(); err != nil {
					return err
				}

				err := next.Process(withAttemptNumber(ctx, attempt), payment)
				if err == nil {
					return nil
				}

				lastErr = err
				if err := ctx.Err(); err != nil {
					return err
				}
				if attempt == options.MaxAttempts || !options.IsTemporary(err) {
					return err
				}

				if err := waitForBackoff(ctx, options.Backoff, attempt, err); err != nil {
					return err
				}
			}

			return lastErr
		})
	}
}

func waitForBackoff(ctx context.Context, backoff BackoffFunc, attempt int, err error) error {
	if backoff == nil {
		return nil
	}

	delay := backoff(attempt, err)
	if delay <= 0 {
		return nil
	}

	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
