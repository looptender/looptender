package netretry

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestInterruptedCommandIsNotReportedAsNetworkGone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	failure := errors.New("interrupted")
	opts := Options{Online: func(ctx context.Context) bool { return ctx.Err() == nil }}
	err := Do(ctx, opts, func() error {
		cancel()
		return failure
	})
	if errors.Is(err, ErrNetworkGone) || !errors.Is(err, context.Canceled) || !errors.Is(err, failure) {
		t.Fatalf("err = %v", err)
	}
}

func TestInterruptedWaitReturnsTheCommandsOwnExitCode(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	opts := Options{
		Online: func(context.Context) bool { return false },
		Sleep:  func(context.Context, time.Duration) { cancel() },
		Log:    func(string) {},
	}
	if code := Command(ctx, opts, exitWith(t, 7)); code != 7 {
		t.Fatalf("code = %d", code)
	}
}
