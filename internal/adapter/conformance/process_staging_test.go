package conformance

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/decide"
)

func checkProcessStaging(t *testing.T, opt Options, results []Result) {
	t.Helper()
	verdict := make(map[string]Outcome)
	for _, result := range results {
		if _, exists := verdict[result.ID]; exists {
			t.Fatalf("duplicate process result %s", result.ID)
		}
		verdict[result.ID] = result.Outcome
	}
	inventory := Cases()
	if len(verdict) != len(inventory) {
		t.Fatalf("got %d process results, want %d", len(verdict), len(inventory))
	}
	for _, c := range inventory {
		want := Pass
		if c.ID == "exact-resume" || c.ID == "state-unwritable" && (runtime.GOOS == "windows" || os.Geteuid() == 0) {
			want = Skipped
		}
		if verdict[c.ID] != want {
			t.Errorf("process %s: got %q, want %s", c.ID, verdict[c.ID], want)
		}
	}
	if t.Failed() {
		return
	}
	t.Run("idle-instead-of-waiting", func(t *testing.T) {
		s, err := opt.Fresh()
		if err != nil {
			t.Fatal(err)
		}
		a, err := s.New()
		if err != nil {
			t.Fatal(err)
		}
		r := &run{ctx: t.Context(), s: s, a: a}
		if err := caseWaiting(r); err != nil {
			t.Fatalf("normal waiting-on-person: %v", err)
		}
		if err := os.WriteFile(filepath.Join(s.Rig.(processRig).dir, "hide-waiting"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		obs, readErr, err := r.stagedRead(Waiting)
		if err != nil || readErr != nil || obs.State != decide.Idle || obs.AwaitingInput {
			t.Fatalf("expected plain idle, got %q awaiting=%t, read %v, stage %v", obs.State, obs.AwaitingInput, readErr, err)
		}
		if err := caseWaiting(r); err == nil || !strings.Contains(err.Error(), "not reported as awaiting input") {
			t.Fatalf("expected waiting-on-person to reject idle, got %v", err)
		}
		verdict["waiting-on-person"] = Fail
		if got := declared(s, verdict); got.Outcome != Fail || !strings.Contains(got.Detail, "structured waiting") {
			t.Fatalf("expected declared-matches to reject hidden waiting: %+v", got)
		}
	})
}

func TestProcessStatusThatCannotAskIsUnverified(t *testing.T) {
	s := subject(t, "process")
	a, err := s.New()
	if err != nil {
		t.Fatal(err)
	}
	r := &run{ctx: t.Context(), s: s, a: a}
	obs, readErr, err := r.stagedRead(unreachable)
	var exit *exec.ExitError
	if err != nil || !errors.As(readErr, &exit) || exit.ExitCode() != 1 || !reflect.DeepEqual(obs, decide.Observation{State: decide.Unknown}) {
		t.Fatalf("got %+v, read %v, stage %v", obs, readErr, err)
	}
	if obs, readErr, err = r.stagedRead(Active); err != nil || readErr != nil || obs.State != decide.Active {
		t.Fatalf("after it answers again: %+v, read %v, stage %v", obs, readErr, err)
	}
}
