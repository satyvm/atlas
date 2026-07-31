package startup

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRetryValueRecoversFromTransientStartupFailure(t *testing.T) {
	attempts := 0
	value, err := RetryValue(context.Background(), time.Millisecond, 2*time.Millisecond, func() (string, error) {
		attempts++
		if attempts < 3 {
			return "", errors.New("dependency not accepting connections")
		}
		return "connected", nil
	})
	if err != nil || value != "connected" || attempts != 3 {
		t.Fatalf("value=%q attempts=%d err=%v", value, attempts, err)
	}
}

func TestRetryValueStopsAtContextDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Millisecond)
	defer cancel()

	_, err := RetryValue(ctx, time.Millisecond, 2*time.Millisecond, func() (string, error) {
		return "", errors.New("still unavailable")
	})
	if err == nil {
		t.Fatal("expected the last dependency error")
	}
}
