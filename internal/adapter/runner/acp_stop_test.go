package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

type genericACPStop struct {
	obs       decide.Observation
	cancelled []string
	methods   []string
	stopTook  time.Duration
	endedIn   time.Duration
	marker    string
}

func stopGenericACPTurn(t *testing.T, mode, waitFor string) genericACPStop {
	t.Helper()
	root := t.TempDir()
	log := filepath.Join(root, "methods.jsonl")
	out := genericACPStop{marker: filepath.Join(root, "agent")}
	a := newGenericACPTestRunner(t, filepath.Join(root, "target"), root, map[string]string{
		"KEEPGOING_GENERIC_ACP_MODE":   mode,
		"KEEPGOING_GENERIC_ACP_MARKER": out.marker,
		"KEEPGOING_TEST_RESULT":        log,
	})
	if err := a.Send(context.Background(), "fictional long task", adapter.ModeAuto); err != nil {
		t.Fatalf("Send: %v", err)
	}
	seen := func() bool {
		b, _ := os.ReadFile(log)
		return strings.Contains(string(b), `"method":"`+waitFor+`"`)
	}
	for deadline := time.Now().Add(10 * time.Second); !seen(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the agent never received %s", waitFor)
		}
	}
	time.Sleep(150 * time.Millisecond)
	started := time.Now()
	if err := a.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	out.stopTook = time.Since(started)
	for {
		st, err := a.dir.statusWithOutputLimit(antigravityStdoutLimit)
		if err != nil {
			t.Fatal(err)
		}
		if st.Phase != Running {
			break
		}
		if time.Since(started) > 8*time.Second {
			t.Fatal("the stopped turn is still running")
		}
		time.Sleep(10 * time.Millisecond)
	}
	out.endedIn = time.Since(started)
	obs, err := a.Observe(context.Background())
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	out.obs = obs
	for _, e := range readGenericACPLog(t, log) {
		if m, ok := e["method"].(string); ok {
			out.methods = append(out.methods, m)
		}
		if s, ok := e["cancelled"].(string); ok {
			out.cancelled = append(out.cancelled, s)
		}
	}
	return out
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, os.ErrNotExist)
}

func TestGenericACPRunnerStopCancelsThePromptAndLetsTheAgentExit(t *testing.T) {
	got := stopGenericACPTurn(t, "await-cancel", "session/prompt")
	if len(got.cancelled) != 1 || got.cancelled[0] != genericACPSession {
		t.Fatalf("session/cancel notices = %v, want one for %s", got.cancelled, genericACPSession)
	}
	if !exists(got.marker + ".clean-exit") {
		t.Fatal("the agent was killed before it could exit after the cancel")
	}
	if got.obs.State == decide.Active || got.obs.State == decide.Idle || got.obs.DeferredInteraction || got.obs.SessionLost {
		t.Fatalf("stopped turn obs = %+v", got.obs)
	}
	if got.obs.ErrorClass != decide.ErrNone && got.obs.ErrorClass != decide.ErrUnknown {
		t.Fatalf("a stop was classified as %v", got.obs.ErrorClass)
	}
}

func TestGenericACPRunnerStopKillsAnAgentThatIgnoresTheCancel(t *testing.T) {
	for _, mode := range []string{"ignore-cancel", "permission-on-cancel"} {
		t.Run(mode, func(t *testing.T) {
			got := stopGenericACPTurn(t, mode, "session/prompt")
			if len(got.cancelled) != 1 {
				t.Fatalf("session/cancel notices = %v, want one", got.cancelled)
			}
			if got.stopTook > 1500*time.Millisecond {
				t.Fatalf("Stop waited %v for the drain; it must return once the request is acknowledged", got.stopTook)
			}
			if got.endedIn < acpStopDrain/2 || got.endedIn > acpStopDrain+2*time.Second {
				t.Fatalf("the turn ended %v after the stop, want about %v", got.endedIn, acpStopDrain)
			}
			if got.obs.State == decide.Active || got.obs.State == decide.Idle || got.obs.DeferredInteraction {
				t.Fatalf("stopped turn obs = %+v", got.obs)
			}
			time.Sleep(3 * time.Second)
			if exists(got.marker + ".survived") {
				t.Fatal("the agent outlived the stop")
			}
		})
	}
}

func TestGenericACPRunnerStopBeforeThePromptSendsNoCancel(t *testing.T) {
	got := stopGenericACPTurn(t, "stall-open", "session/new")
	if len(got.cancelled) != 0 {
		t.Fatalf("session/cancel was sent with no prompt in flight: %v", got.cancelled)
	}
	for _, m := range got.methods {
		if m == "session/cancel" || m == "session/prompt" {
			t.Fatalf("agent received %v", got.methods)
		}
	}
	if got.endedIn > time.Second {
		t.Fatalf("a stop with nothing to cancel took %v", got.endedIn)
	}
	if got.obs.State == decide.Active || got.obs.State == decide.Idle || got.obs.DeferredInteraction {
		t.Fatalf("stopped turn obs = %+v", got.obs)
	}
}
