package bb

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func TestShowOutputDrainsAfterOverflow(t *testing.T) {
	var dst showOutput
	chunk := bytes.Repeat([]byte(" "), 32<<10)
	write := func(p []byte) {
		t.Helper()
		if n, err := dst.Write(p); n != len(p) || err != nil {
			t.Fatalf("write = %d, %v", n, err)
		}
	}
	for i := 0; i < 256; i++ {
		write(chunk)
	}
	if dst.overflow || dst.buf.Len() != 8<<20 {
		t.Fatal("did not retain exactly 8 MiB")
	}
	write([]byte(" "))
	write(chunk)
	if !dst.overflow || dst.buf.Cap() != 0 {
		t.Fatal("retained output after overflow")
	}
}

func TestShowOutputConsumers(t *testing.T) {
	const parent, child = "thr_parent", "thr_child"
	ctx := context.Background()
	for _, tc := range []struct {
		name, body string
		err        error
	}{
		{"idle", `{"thread":{"id":"thr_child","status":"idle","parentThreadId":"thr_parent","queuedMessageCount":0,"title":"private","projectId":"project","environmentId":"env","providerId":"provider"},"environment":{"hostId":"host"}}`, nil},
		{"failed", `{"thread":{"status":"error"}}`, nil},
		{"gone", `{"ok":false,"error":{"code":"thread_not_found"}}`, errors.New("private failure")},
		{"coded", `{"ok":false,"error":{"code":"private_code"}}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := bytes.Repeat([]byte(" "), (8<<20)+1)
			copy(out, tc.body)
			calls := 0
			a := NewWithRunner(config.BB{Thread: parent}, func(_ context.Context, _ string, args ...string) ([]byte, error) {
				calls++
				if len(args) != 4 || args[0] != "thread" || args[1] != "show" {
					t.Fatalf("unexpected command %v", args)
				}
				return out, tc.err
			})
			obs, err := a.Observe(ctx)
			if calls != 1 || !reflect.DeepEqual(obs, decide.Observation{State: decide.Unknown}) || err == nil || err.Error() != "bb thread show: response exceeds 8 MiB" {
				t.Fatalf("unexpected observation or error after %d calls", calls)
			}
			if failed, err := a.StillFailed(ctx); failed || !errors.Is(err, errShowOverflow) {
				t.Fatal("retry check accepted overflow")
			}
			if !a.readChild(ctx, child).unknown || a.InspectLane(ctx, child).Verified {
				t.Fatal("child status trusted")
			}
			if lane, gone := a.showLane(ctx, child, parent); lane.Verified || gone {
				t.Fatal("lane verified or gone")
			}
			if a.threadOptions(ctx).Read || a.ContinuationTitle(ctx, child, "fallback") != "fallback" {
				t.Fatal("options or title trusted")
			}
			if _, err := a.PlaceOf(ctx, child); err == nil || err.Error() != "bb thread show: failed" {
				t.Fatal("place decoded")
			}
			if _, err := a.InfoOf(ctx, child); err == nil || err.Error() != "bb thread show: failed" {
				t.Fatal("thread info decoded")
			}
			if host, err := a.ReadThreadHostID(ctx, child); host != "" || err == nil {
				t.Fatal("host trusted")
			}
		})
	}
}
