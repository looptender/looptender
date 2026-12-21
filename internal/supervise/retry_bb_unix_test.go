//go:build unix

package supervise

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
)

const fakeBBScript = `#!/bin/sh
d="$FAKE_BB_DIR"
echo "$*" >> "$d/calls"
case "$1 $2" in
"thread show") cat "$d/show" ;;
"thread list") echo '[]' ;;
"thread log") cat "$d/log" ;;
"thread interactions") echo '[]' ;;
"thread tell") cat > /dev/null; echo '{"ok":true}' ;;
"thread retry") echo '{"ok":true,"threadId":"thr_primary","delivery":"sent","turnRequestId":"req_example1","attempt":2}' ;;
*) echo '{"ok":true}' ;;
esac
`

func TestIncidentRepromptedTurnGoesSilentWhileActive(t *testing.T) {
	for _, tracked := range []bool{true, false} {
		t.Run(map[bool]string{true: "git_tracked", false: "no_git_tracking"}[tracked], func(t *testing.T) {
			w := newWorld(t, true, false)
			w.cfg.Loop.Progress.MaxNudges = 3
			if tracked {
				w.cfg.Loop.Progress.Repositories = []string{"/example/project"}
			}
			dir := t.TempDir()
			t.Setenv("FAKE_BB_DIR", dir)
			cli := filepath.Join(dir, "bb")
			testexec.Shared(t, cli, fakeBBScript)
			w.cfg.Loop.BB.CLI = cli
			var events []string
			add := func(minute int, typ, data string) {
				events = append(events, fmt.Sprintf(`{"seq":%d,"createdAt":%d,"type":%q,"data":%s}`, len(events)+1, t0.Add(time.Duration(minute)*time.Minute).UnixMilli(), typ, data))
				if err := os.WriteFile(filepath.Join(dir, "log"), []byte("["+strings.Join(events, ",")+"]"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			show := func(status string, queued int) {
				if err := os.WriteFile(filepath.Join(dir, "show"), []byte(fmt.Sprintf(`{"thread":{"status":%q,"queuedMessageCount":%d}}`, status, queued)), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			const turn = `{"providerThreadId":"p1"}`
			const notice = `{"willRetry":true,"errorInfo":{"category":"unknown","providerCode":"unknown"}}`
			add(-40, "turn/started", turn)
			add(-39, "provider/error", notice)
			add(-38, "turn/completed", `{"providerThreadId":"p1","status":"failed"}`)
			add(-20, "provider/error", notice)
			show("error", 0)

			tells := func() int {
				b, _ := os.ReadFile(filepath.Join(dir, "calls"))
				return strings.Count(string(b), "thread tell thr_primary ")
			}
			retries := func() int {
				b, _ := os.ReadFile(filepath.Join(dir, "calls"))
				return strings.Count(string(b), "thread retry thr_primary ")
			}
			sends := func() int { return tells() + retries() }
			got := map[int]string{}
			queued := 0
			for minute := 0; minute <= 250; minute += 10 {
				opts := w.opts(t0.Add(time.Duration(minute) * time.Minute))
				opts.NewAdapter = factory.New
				opts.Fingerprint = func([]string) (string, error) { return "same", nil }
				before := sends()
				r, err := Tick(context.Background(), w.cfg, opts)
				if err != nil {
					t.Fatalf("+%dm: %v", minute, err)
				}
				if r.Action != "none" {
					got[minute] = r.Action
				}
				switch r.Action {
				case "reprompt":
					add(minute, "client/turn/requested", `{}`)
					add(minute, "turn/started", turn)
					add(minute+1, "provider/error", notice)
					show("active", 0)
				case "nudge":
					queued++
					add(minute, "client/turn/requested", `{}`)
					show("active", queued)
				}
				if (sends() > before) != (r.Action == "reprompt" || r.Action == "nudge") {
					t.Fatalf("+%dm: %+v sends=%d", minute, r, sends())
				}
				if tracked && (minute == 120 || minute == 180) && (r.Reason != decide.QueueDeferredReason || queued != 1) {
					t.Fatalf("+%dm: expected a skipped nudge behind one queued prompt: %+v", minute, r)
				}
				if minute == 10 && r.Reason != "provider is retrying the turn" {
					t.Fatalf("fresh notice in the re-prompted turn not honored: %+v", r)
				}
				if minute == 20 && (r.Reason != "active" || r.RetrySignal != "expired") {
					t.Fatalf("silent notice still honored: %+v", r)
				}
			}
			want := map[int]string{0: "reprompt", 60: "nudge", 240: "await_user"}
			note := "no progress after 3 nudge intervals (2 skipped because input was queued)"
			if !tracked {
				want = map[int]string{0: "reprompt", 230: "await_user"}
				note = "provider retry went silent on an active session for 3h30m0s"
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("actions by minute\n got %v\nwant %v", got, want)
			}
			nudges := 0
			for _, action := range got {
				if action == "nudge" {
					nudges++
				}
			}
			if retries() != 1 || tells() != nudges {
				t.Fatalf("%d turn retries and %d prompts for one re-prompt and %d nudges", retries(), tells(), nudges)
			}
			ctl, _ := control.Load(w.dir)
			st, _ := state.Load(w.dir)
			if !ctl.AwaitingUser || !strings.HasPrefix(ctl.Note, note) || strings.Count(w.reportTypes(), "await_user") != 1 || st.Reprompts != 1 {
				t.Fatalf("hold=%+v reports=%s reprompts=%d", ctl, w.reportTypes(), st.Reprompts)
			}
		})
	}
}

func TestIncidentRetrySeriesAfterFailedCompletion(t *testing.T) {
	w := newWorld(t, true, false)
	dir := t.TempDir()
	t.Setenv("FAKE_BB_DIR", dir)
	cli := filepath.Join(dir, "bb")
	testexec.Shared(t, cli, fakeBBScript)
	w.cfg.Loop.BB.CLI = cli
	midnight := time.Date(2030, 3, 4, 0, 0, 0, 0, time.UTC)
	clock := func(h, m, s int) time.Time {
		return midnight.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(s)*time.Second)
	}
	var events []string
	add := func(at time.Time, typ, data string) {
		events = append(events, fmt.Sprintf(`{"seq":%d,"createdAt":%d,"type":%q,"data":%s}`, len(events)+1, at.UnixMilli(), typ, data))
		if err := os.WriteFile(filepath.Join(dir, "log"), []byte("["+strings.Join(events, ",")+"]"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const turn = `{"providerThreadId":"p1"}`
	const notice = `{"willRetry":true,"errorInfo":{"category":"unknown","providerCode":"unknown"}}`
	const gaveUp = `{"errorInfo":{"category":"unknown","providerCode":"unknown"}}`
	const failed = `{"providerThreadId":"p1","status":"failed"}`
	series := func(first time.Time) time.Time {
		at := first
		add(at, "provider/error", notice)
		for _, gap := range []int{1, 1, 2, 4, 9, 18, 36, 37, 36} {
			at = at.Add(time.Duration(gap) * time.Second)
			add(at, "provider/error", notice)
		}
		return at
	}
	add(clock(0, 10, 0), "turn/started", turn)
	end := series(clock(0, 12, 0))
	add(end.Add(5*time.Second), "provider/error", gaveUp)
	add(end.Add(6*time.Second), "turn/completed", failed)
	add(clock(0, 23, 0), "turn/started", turn)
	end = series(clock(0, 23, 20))
	add(end.Add(5*time.Second), "provider/error", gaveUp)
	add(clock(0, 26, 0), "turn/completed", failed)
	if last := series(clock(0, 26, 6)); !last.Equal(clock(0, 28, 30)) {
		t.Fatalf("fixture: last notice at %s", last)
	}
	if err := os.WriteFile(filepath.Join(dir, "show"), []byte(`{"thread":{"status":"error","queuedMessageCount":0}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	got := map[string]string{}
	for at := clock(0, 30, 0); !at.After(clock(1, 40, 0)); at = at.Add(10 * time.Minute) {
		opts := w.opts(at)
		opts.NewAdapter = factory.New
		r, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatalf("%s: %v", at.Format("15:04"), err)
		}
		if r.State != "error" && r.Reason != "awaiting user" || r.Handoff != nil {
			t.Fatalf("%s: %+v", at.Format("15:04"), r)
		}
		got[at.Format("15:04")] = r.Action + ": " + r.Reason
		if r.Action == "reprompt" {
			add(at, "client/turn/requested", `{}`)
			add(at.Add(time.Second), "turn/started", turn)
			add(at.Add(2*time.Second), "provider/error", gaveUp)
			add(at.Add(3*time.Second), "turn/completed", failed)
		}
	}
	want := map[string]string{
		"00:30": "none: provider is retrying the turn",
		"00:40": "none: provider is retrying the turn",
		"00:50": "reprompt: error: unknown",
		"01:00": "reprompt: error: unknown",
		"01:10": "await_user: error persisted after re-prompts",
		"01:20": "none: awaiting user", "01:30": "none: awaiting user", "01:40": "none: awaiting user",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("checks\n got %v\nwant %v", got, want)
	}
}

func TestFailedBBStatusReadTakesNoAction(t *testing.T) {
	for _, status := range []string{"idle", "active", "error"} {
		t.Run(status, func(t *testing.T) {
			w := newWorld(t, true, true)
			dir := t.TempDir()
			t.Setenv("FAKE_BB_DIR", dir)
			t.Setenv("FAKE_BB_STATUS", status)
			cli := filepath.Join(dir, "bb")
			testexec.Shared(t, cli, `#!/bin/sh
echo "$*" >> "$FAKE_BB_DIR/calls"
printf '{"thread":{"id":"thr_primary","status":"%s","queuedMessageCount":0}}\n' "$FAKE_BB_STATUS"
exit 3
`)
			w.cfg.Loop.BB.CLI = cli
			for i := range w.cfg.FallbackSet.Candidates {
				w.cfg.FallbackSet.Candidates[i].BB.CLI = cli
			}
			opts := w.opts(t0)
			opts.NewAdapter = factory.New
			got, err := Tick(context.Background(), w.cfg, opts)
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 3 {
				t.Fatalf("want status exit 3, got %v", err)
			}
			calls, err := os.ReadFile(filepath.Join(dir, "calls"))
			if err != nil {
				t.Fatal(err)
			}
			if string(calls) != "thread show thr_primary --json\n" || got.State != "unknown" || got.Action != "none" || got.Handoff != nil || len(w.probes) != 0 {
				t.Fatalf("calls %q, probes %v, result %+v", calls, w.probes, got)
			}
		})
	}
}
