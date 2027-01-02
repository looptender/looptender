package daemoninfo

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestShutdownAnswerArrivesWhenTheHandlerIsSlow(t *testing.T) {
	for name, want := range map[string]error{"accepted": nil, "refused": &ShutdownRefusal{Reason: ShutdownBusy}} {
		dir := t.TempDir()
		server, err := Start(dir, "v0.0.0", false)
		if err != nil {
			t.Fatal(err)
		}
		defer server.Close()
		server.EnableShutdown(func(ShutdownRequest) error {
			time.Sleep(400 * time.Millisecond)
			return want
		})
		snap, err := Query(context.Background(), dir)
		if err != nil {
			t.Fatal(err)
		}
		got := Shutdown(context.Background(), dir, snap, "binding", "caller", nil)
		var refusal *ShutdownRefusal
		switch {
		case want == nil && got != nil:
			t.Errorf("%s: %v", name, got)
		case want != nil && (!errors.As(got, &refusal) || refusal.Reason != ShutdownBusy):
			t.Errorf("%s: %v", name, got)
		}
	}
}
