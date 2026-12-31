package supervise

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/state"
)

func unknownErrorKinds(t *testing.T, w *world) []state.UnknownErrorEntry {
	t.Helper()
	u, err := state.LoadUnknownErrors(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	return u.Kinds
}

func versionedTick(t *testing.T, w *world, at time.Time, version string, reads *int, dry bool) {
	t.Helper()
	o := w.opts(at)
	o.DryRun = dry
	o.AppVersion = func(context.Context, config.Agent) string { *reads++; return version }
	if _, err := Tick(context.Background(), w.cfg, o); err != nil {
		t.Fatal(err)
	}
}

func TestAnUnknownErrorIsCountedOncePerTurnWithTheAppsVersion(t *testing.T) {
	w, p := unfamiliarWorld(t)
	reads := 0
	versionedTick(t, w, t0, "1.2.3", &reads, true)
	if _, err := os.Stat(filepath.Join(w.dir, state.UnknownErrorsName)); !os.IsNotExist(err) || reads != 0 {
		t.Fatalf("a dry run recorded: %v, %d version reads", err, reads)
	}
	for i := range 3 {
		versionedTick(t, w, t0.Add(time.Duration(i)*10*time.Minute), "1.2.3", &reads, false)
	}
	got := unknownErrorKinds(t, w)
	if len(got) != 1 || got[0].Count != 1 || got[0].Code != "example_new_code" || got[0].HTTPStatus != 429 || got[0].Version != "1.2.3" || reads != 1 {
		t.Fatalf("%+v, %d version reads", got, reads)
	}
	resume(t, w)
	p.obs.ErrorTurn = "thr_example/turn-2"
	versionedTick(t, w, t0.Add(time.Hour), "1.2.4", &reads, false)
	if got = unknownErrorKinds(t, w); len(got) != 1 || got[0].Count != 2 || got[0].Version != "1.2.4" || !got[0].FirstAt.Equal(t0) {
		t.Fatalf("%+v", got)
	}
}

func TestOnlyUnknownErrorsAreRecorded(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*decide.Observation)
		kinds  int
	}{
		"no code at all":    {func(o *decide.Observation) { o.Unfamiliar, o.Evidence = decide.UnfamiliarError{}, evidence.Detail{} }, 1},
		"a usage limit":     {func(o *decide.Observation) { o.ErrorClass = decide.ErrRateLimit }, 0},
		"a refusal":         {func(o *decide.Observation) { o.ErrorClass = decide.ErrRefused }, 0},
		"a restriction":     {func(o *decide.Observation) { o.ErrorClass = decide.ErrRestricted }, 0},
		"idle":              {func(o *decide.Observation) { o.State, o.ErrorClass = decide.Idle, decide.ErrNone }, 0},
		"the code not read": {func(o *decide.Observation) { o.Unfamiliar.Code = adapter.CodeNotRead }, 0},
	} {
		t.Run(name, func(t *testing.T) {
			w, p := unfamiliarWorld(t)
			c.change(&p.obs)
			runTick(t, w, t0)
			if got := unknownErrorKinds(t, w); len(got) != c.kinds {
				t.Fatalf("%+v", got)
			}
		})
	}
}

func TestAnErrorWithNoTurnNameIsCountedAgainOnlyAfterASend(t *testing.T) {
	w, p := unfamiliarWorld(t)
	p.obs.ErrorTurn = ""
	w.cfg.Loop.Errors.Backoff.Duration = 30 * time.Minute
	for i := range 3 {
		runTick(t, w, t0.Add(time.Duration(i)*time.Minute))
	}
	sent := len(p.sent)
	if got := unknownErrorKinds(t, w); len(got) != 1 || got[0].Count > int64(sent)+1 || got[0].Count < 1 {
		t.Fatalf("%+v after %d sends", got, sent)
	}
}

func TestADamagedRecordOfUnknownErrorsIsKept(t *testing.T) {
	w, _ := unfamiliarWorld(t)
	path := filepath.Join(w.dir, state.UnknownErrorsName)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := runTick(t, w, t0)
	if b, err := os.ReadFile(path); err != nil || string(b) != "{" || res.Action != "reprompt" {
		t.Fatalf("%q %v %+v", b, err, res)
	}
}

func TestACheckThatCannotSeeTheSessionDoesNotCountTheErrorAgain(t *testing.T) {
	w, p := unfamiliarWorld(t)
	w.cfg.Loop.Errors.Backoff.Duration = 12 * time.Hour
	p.obs.ErrorTurn = ""
	failed := p.obs
	for i, obs := range []decide.Observation{failed, {State: decide.Unknown}, failed} {
		p.obs = obs
		runTick(t, w, t0.Add(time.Duration(i)*time.Minute))
	}
	if got := unknownErrorKinds(t, w); len(got) != 1 || got[0].Count != 1 || len(p.sent) != 0 {
		t.Fatalf("%+v after %d sends", got, len(p.sent))
	}
}

func TestTheVersionIsNotReadWhenTheErrorCannotBeRecorded(t *testing.T) {
	w, _ := unfamiliarWorld(t)
	reads := 0
	x := &tick{ctx: t.Context(), loop: w.cfg.Loop, now: t0, deadline: time.Now().Add(time.Minute), res: &Result{},
		opts: Options{Clock: time.Now, AppVersion: func(context.Context, config.Agent) string { reads++; return "1.2.3" }}}
	x.loop.StateDir = filepath.Join(w.dir, "example-missing", "state")
	obs := decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, ErrorTurn: "thr_example/turn-1"}
	x.recordUnknownError(nil, w.cfg.Loop.Agent, state.Primary, obs)
	if reads != 0 || len(x.res.Warnings) != 1 {
		t.Fatalf("%d version reads, %v", reads, x.res.Warnings)
	}
}
