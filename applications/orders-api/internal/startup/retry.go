package startup

import (
	"context"
	"time"
)

// RetryValue retries a dependency constructor with bounded exponential backoff.
func RetryValue[T any](
	ctx context.Context,
	initialBackoff time.Duration,
	maxBackoff time.Duration,
	operation func() (T, error),
) (T, error) {
	backoff := initialBackoff
	for {
		value, err := operation()
		if err == nil {
			return value, nil
		}

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			var zero T
			return zero, err
		case <-timer.C:
		}

		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}
