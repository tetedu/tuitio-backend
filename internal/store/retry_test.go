package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRetryUntilSucceedsFirstTry(t *testing.T) {
	calls := 0
	err := retryUntil(context.Background(), time.Second, time.Millisecond, 5*time.Millisecond, func() error {
		calls++
		return nil
	})
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1", calls)
	}
}

func TestRetryUntilSucceedsAfterFailures(t *testing.T) {
	calls := 0
	err := retryUntil(context.Background(), 2*time.Second, time.Millisecond, 5*time.Millisecond, func() error {
		calls++
		if calls < 4 {
			return errors.New("not ready")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if calls != 4 {
		t.Errorf("calls = %d, want 4", calls)
	}
}

func TestRetryUntilReturnsLastErrorAfterDeadline(t *testing.T) {
	want := errors.New("still down")
	calls := 0
	// maxWait 0 means the deadline has passed by the time the first attempt
	// fails, so it tries exactly once and surfaces that attempt's error.
	err := retryUntil(context.Background(), 0, time.Millisecond, 5*time.Millisecond, func() error {
		calls++
		return want
	})
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1", calls)
	}
}

func TestRetryUntilStopsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	want := errors.New("down")
	calls := 0
	// Cancel after the first failure; the pending backoff should abort and the
	// loop should return the last attempt's error rather than hanging.
	err := retryUntil(ctx, time.Hour, 50*time.Millisecond, time.Second, func() error {
		calls++
		cancel()
		return want
	})
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1", calls)
	}
}
