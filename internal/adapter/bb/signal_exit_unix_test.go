//go:build unix

package bb

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/testexec"
)

func TestSignalExitOfABBCommandIsCounted(t *testing.T) {
	dir := t.TempDir()
	script := func(name, body string) *Adapter {
		path := filepath.Join(dir, name)
		testexec.Script(t, path, "#!/bin/sh\n"+body+"\n")
		return New(config.BB{Thread: "thr_example123", CLI: path})
	}
	killed := script("killed", "kill -9 $$")
	if _, err := killed.exec(context.Background(), "", "thread", "show", "thr_example123", "--json"); err == nil || killed.SignalExits() != 1 {
		t.Fatalf("%v, %d signal exits", err, killed.SignalExits())
	}
	var _ adapter.SignalExitReporter = killed

	failed := script("failed", "exit 3")
	if _, err := failed.exec(context.Background(), "", "thread", "show"); err == nil || failed.SignalExits() != 0 {
		t.Fatalf("%v, %d signal exits", err, failed.SignalExits())
	}
	slow := script("slow", "sleep 30")
	slow.Timeout = 200 * time.Millisecond
	if _, err := slow.exec(context.Background(), "", "thread", "show"); !errors.Is(err, errStopped) || slow.SignalExits() != 0 {
		t.Fatalf("a command stopped at the adapter's own limit was counted as a signal exit: %v, %d", err, slow.SignalExits())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := killed.exec(ctx, "", "thread", "show"); !errors.Is(err, errStopped) || killed.SignalExits() != 1 {
		t.Fatalf("cancelled execution changed the signal count: %v, %d", err, killed.SignalExits())
	}

}

func TestShowOutputCLI(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fixture")
	testexec.Script(t, path, `#!/bin/sh
if [ "$2" != show ] && [ "$3" != thr_large ]; then
    echo '[]'
    exit 0
fi
cat "$0.json" || exit 1
case "$3" in
thr_signal) cat "$0.json" || exit 1; kill -9 $$ ;;
thr_slow) exec sleep 30 ;;
esac
`)
	a := New(config.BB{Thread: "thr_example", CLI: path})
	ctx := context.Background()
	body := bytes.Repeat([]byte(" "), (8<<20)+1)
	copy(body, `{"thread":{"status":"idle"}}`)
	set := func(p []byte) {
		t.Helper()
		if err := os.WriteFile(path+".json", p, 0600); err != nil {
			t.Fatal(err)
		}
	}
	set(body[:8<<20])
	if out, err := a.showThread(ctx, "thr_example"); err != nil || !bytes.Equal(out, body[:8<<20]) {
		t.Fatalf("boundary: %d bytes, %v", len(out), err)
	}
	if obs, err := a.Observe(ctx); err != nil || obs.State != decide.Idle {
		t.Fatalf("boundary observation: %v, %v", obs.State, err)
	}
	set(body)
	if out, err := a.exec(ctx, "", "thread", "show", "thr_example", "--json"); out != nil || !errors.Is(err, errShowOverflow) || a.SignalExits() != 0 {
		t.Fatalf("overflow: %d bytes, %v, %d signal exits", len(out), err, a.SignalExits())
	}
	for _, command := range []string{"log", "list", "tell", "stop"} {
		if out, err := a.exec(ctx, "", "thread", command, "thr_large", "--json"); err != nil || !bytes.Equal(out, body) {
			t.Fatalf("%s: %d bytes, %v", command, len(out), err)
		}
	}
	if out, err := a.showThread(ctx, "thr_signal"); out != nil || !errors.Is(err, errShowOverflow) || a.SignalExits() != 1 {
		t.Fatalf("signal: %d bytes, %v, %d signal exits", len(out), err, a.SignalExits())
	}
	a.Timeout = time.Second
	if out, err := a.showThread(ctx, "thr_slow"); out != nil || !errors.Is(err, errStopped) || a.SignalExits() != 1 {
		t.Fatalf("timeout: %d bytes, %v, %d signal exits", len(out), err, a.SignalExits())
	}
}
