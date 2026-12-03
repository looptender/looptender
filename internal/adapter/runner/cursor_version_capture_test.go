package runner

import (
	"bytes"
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
)

const capturedCursorVersion = "2026.09.18-9a7762b"

func paddedCursorVersion(size int) string {
	// The fixture prints one extra newline; bound the raw bytes, not TrimSpace.
	return capturedCursorVersion + strings.Repeat(" ", size-len(capturedCursorVersion)-1)
}

func TestCursorVersionCaptureBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, output, want string }{
		{"valid", "", capturedCursorVersion},
		{"128", paddedCursorVersion(128), capturedCursorVersion},
		{"129", paddedCursorVersion(129), ""},
		{"burst", "burst", ""},
		{"invalid", "not-a-version", ""},
		{"nonzero", "fail", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, deliveries := operationFixture(t, "", "1", false)
			c.cfg.Env["KEEPGOING_CURSOR_FIXTURE_VERSION"] = tc.output
			if got := c.version(context.Background()); got != tc.want {
				t.Fatalf("version %q want %q", got, tc.want)
			}
			if deliveryCount(t, deliveries) != 0 {
				t.Fatal("version command delivered a turn")
			}
			if _, err := os.Stat(c.dir.path("run.json")); !os.IsNotExist(err) {
				t.Fatal("version query created turn state", err)
			}
		})
	}
}

func TestCursorVersionCaptureCancellation(t *testing.T) {
	for _, pre := range []bool{true, false} {
		t.Run(map[bool]string{true: "before-start", false: "during-output"}[pre], func(t *testing.T) {
			c, _, deliveries := operationFixture(t, "", "1", false)
			c.cfg.Env["KEEPGOING_CURSOR_FIXTURE_VERSION"] = "block"
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if pre {
				cancel()
			}
			done := make(chan string, 1)
			finished := make(chan struct{})
			versionPath := c.cfg.Env["KEEPGOING_CURSOR_FIXTURE_VERSION_RECEIPT"]
			t.Cleanup(func() {
				cancel()
				select {
				case <-finished:
				case <-time.After(3 * time.Second):
					t.Error("version fixture did not unwind")
				}
			})
			go func() { defer close(finished); done <- c.version(ctx) }()
			if !pre {
				receipt(t, versionPath)
				cancel()
			}
			select {
			case got := <-done:
				if got != "" {
					t.Fatal("cancelled version accepted", got)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("owned version subprocess did not return after cancellation")
			}
			if pre {
				if _, e := os.Stat(versionPath); !os.IsNotExist(e) {
					t.Fatal("pre-cancelled query started", e)
				}
			}
			if deliveryCount(t, deliveries) != 0 {
				t.Fatal("version cancellation delivered turn")
			}
		})
	}
}

func TestCursorVersionCaptureSendMarkersAndRetry(t *testing.T) {
	for _, tc := range []struct {
		name, output string
		recorded     bool
	}{
		{"valid", "", true}, {"128", paddedCursorVersion(128), true},
		{"129", paddedCursorVersion(129), false}, {"burst", "burst", false},
		{"invalid", "not-a-version", false}, {"nonzero", "fail", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, deliveries := operationFixture(t, "", "1", false)
			c.cfg.Env["KEEPGOING_CURSOR_FIXTURE_VERSION"] = tc.output
			if e := c.Send(context.Background(), "fictional first prompt", adapter.ModeAuto); e != nil {
				t.Fatal("version failure refused admitted launch", e)
			}
			waitFor(t, c.dir, Finished)
			if deliveryCount(t, deliveries) != 1 {
				t.Fatal("first launch not exactly once")
			}
			marker, e := os.ReadFile(c.dir.path(cursorTurnVersionName))
			if tc.recorded {
				if e != nil || string(marker) != capturedCursorVersion+"\n" {
					t.Fatal("valid marker missing", e)
				}
			} else if !os.IsNotExist(e) {
				t.Fatal("unverified version marker saved", string(marker), e)
			}
			before := sendRecords(t, c.dir)
			if e := os.Remove(versionReceipt(c)); e != nil {
				t.Fatal(e)
			}
			e = c.Send(context.Background(), "fictional next prompt", adapter.ModeAuto)
			if tc.recorded {
				if e != nil {
					t.Fatal("verified-version fresh retry refused", e)
				}
				waitFor(t, c.dir, Finished)
				if deliveryCount(t, deliveries) != 2 {
					t.Fatal("verified retry not delivered once")
				}
			} else {
				if e == nil {
					t.Fatal("missing version authorized fresh retry")
				}
				if deliveryCount(t, deliveries) != 1 || !reflect.DeepEqual(before, sendRecords(t, c.dir)) {
					t.Fatal("refusal changed turn or delivered")
				}
				if _, e := os.Stat(versionReceipt(c)); !os.IsNotExist(e) {
					t.Fatal("refused retry queried version", e)
				}
			}
		})
	}
}

// This tests the reused retention primitive, not process RSS or the wiring of
// Cursor.version. Result-only overflow tests also pass with unbounded Output.
func TestCursorVersionCaptureBufferRetention(t *testing.T) {
	b := &boundedBuffer{limit: 128}
	for _, chunk := range [][]byte{bytes.Repeat([]byte("x"), 64), bytes.Repeat([]byte(" "), 1<<20), []byte("tail")} {
		n, e := b.Write(chunk)
		if e != nil || n != len(chunk) || b.buf.Len() > 128 {
			t.Fatal("collector retention/drain contract violated", n, e, b.buf.Len())
		}
	}
	if !b.over || b.buf.Len() != 128 {
		t.Fatal("overflow not retained as uncertainty")
	}
}
