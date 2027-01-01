package supervise

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/wakehint"
)

func rewindChecks(t *testing.T, dir string, by time.Duration) {
	t.Helper()
	st, err := state.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []*time.Time{&st.CheckedAt, &st.CheckFinishedAt, &st.LastProgressAt, &st.LastSendAttemptAt, &st.LastSentAt, &st.LastRepromptAt} {
		if !at.IsZero() {
			*at = at.Add(-by)
		}
	}
	if err := state.Save(dir, st); err != nil {
		t.Fatal(err)
	}
}

func checkEarlyErrorTurns(t *testing.T, w *world, check func() Result, turnFails func(), early func() bool, sends func() int) {
	t.Helper()
	const maxReprompts = 3
	w.cfg.Loop.Errors.MaxReprompts = maxReprompts
	step := func(name, action, reason string, sent int) {
		t.Helper()
		if r := check(); r.Action != action || !strings.Contains(r.Reason, reason) || sends() != sent {
			t.Fatalf("%s: %+v with %d sends, want %s (%s) with %d", name, r, sends(), action, reason, sent)
		}
	}
	endTurn := func(name string) {
		t.Helper()
		turnFails()
		rewindChecks(t, w.dir, time.Minute)
		if !early() {
			t.Fatalf("%s: a failed turn did not bring the check forward", name)
		}
	}
	step("first wake", "wake", "", 1)
	endTurn("first wake")
	step("first failure", "reprompt", "error: unknown", 2)
	for n := 2; n <= maxReprompts; n++ {
		name := fmt.Sprintf("re-prompt %d", n)
		endTurn(name)
		step(name+" inside the error wait", "none", "backing off after error", n)
		rewindChecks(t, w.dir, w.cfg.Loop.Errors.Backoff.Duration)
		step(name+" after the error wait", "reprompt", "error: unknown", n+1)
	}
	endTurn("last re-prompt")
	step("at the limit", "await_user", "error persisted after re-prompts", maxReprompts+1)
	rewindChecks(t, w.dir, w.cfg.Loop.Errors.Backoff.Duration)
	if r := check(); r.Action != "none" || sends() != maxReprompts+1 {
		t.Fatalf("after the hold: %+v with %d sends", r, sends())
	}
	if ctl, err := control.Load(w.dir); err != nil || !ctl.AwaitingUser {
		t.Fatalf("control %+v %v", ctl, err)
	}
}

func TestBBFailedTurnsBringChecksForwardWithinTheErrorLimits(t *testing.T) {
	w := newWorld(t, true, false)
	var events []string
	status, sent := "idle", 0
	add := func(typ, data string) {
		events = append(events, fmt.Sprintf(`{"seq":%d,"createdAt":%d,"type":%q,"data":%s}`, len(events)+1, time.Now().UnixMilli(), typ, data))
	}
	newAdapter := factory.Func(func(ag config.Agent, stateDir, _ string) (adapter.Adapter, error) {
		return bb.NewWithRunner(*ag.BB, func(_ context.Context, _ string, args ...string) ([]byte, error) {
			switch strings.Join(args[:min(2, len(args))], " ") {
			case "thread show":
				return fmt.Appendf(nil, `{"thread":{"status":%q}}`, status), nil
			case "thread list", "thread interactions":
				return []byte(`[]`), nil
			case "thread log":
				return []byte("[" + strings.Join(events, ",") + "]"), nil
			case "thread tell":
				sent++
			case "thread retry":
				sent++
				return []byte(`{"ok":true,"threadId":"thr_primary","delivery":"sent","turnRequestId":"req_example1","attempt":2}`), nil
			}
			return []byte(`{"ok":true}`), nil
		}).WithStateDir(stateDir), nil
	})
	check := func() Result {
		t.Helper()
		opts := w.opts(time.Now())
		opts.NewAdapter = newAdapter
		r, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	checkEarlyErrorTurns(t, w, check, func() {
		add("client/turn/requested", `{}`)
		add("turn/started", `{"providerThreadId":"p1"}`)
		add("provider/error", `{"providerThreadId":"p1","willRetry":false,"errorInfo":{"category":"unknown","providerCode":"unknown"}}`)
		add("turn/completed", `{"providerThreadId":"p1","status":"failed"}`)
		status = "error"
	}, func() bool { return PollWake(context.Background(), w.cfg, newAdapter) }, func() int { return sent })
}

func TestACPFailedTurnsBringChecksForwardWithinTheErrorLimits(t *testing.T) {
	w := newAGYSuperviseWorld(t, false)
	w.setMode(t, "prompt_error")
	check := func() Result {
		t.Helper()
		r, err := w.tick(t, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	consumedAt := time.Now()
	early := func() bool {
		t.Helper()
		consumedAt = consumedAt.Add(w.cfg.Loop.Errors.Backoff.Duration)
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			ok, _, err := wakehint.ConsumePending(w.dir, wakehint.Policy{}, consumedAt)
			if err != nil {
				t.Fatal(err)
			}
			if ok {
				return true
			}
			time.Sleep(25 * time.Millisecond)
		}
		return false
	}
	sends := func() int {
		n := 0
		w.waitNotRunning(t)
		for _, e := range w.readLog(t) {
			if e["op"] == "session/prompt" {
				n++
			}
		}
		return n
	}
	checkEarlyErrorTurns(t, w.world, check, func() { w.waitNotRunning(t) }, early, sends)
}
