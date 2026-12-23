//go:build unix

package supervise

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
)

type processLoop struct {
	*world
	mode, sends string
}

func newProcessLoop(t *testing.T, codes map[int]string) processLoop {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	w := newWorld(t, true, true)
	for _, c := range w.cfg.FallbackSet.Candidates {
		w.probeOK[c.ID] = true
	}
	bin := t.TempDir()
	p := processLoop{w, filepath.Join(bin, "mode"), filepath.Join(bin, "sends")}
	status, resume := filepath.Join(bin, "status.sh"), filepath.Join(bin, "resume.sh")
	testexec.Script(t, status, "#!/bin/sh\nstate=$(cat \""+p.mode+"\" 2>/dev/null)\n[ \"$state\" = unreachable ] && exit 1\n[ \"$state\" = contradiction ] && echo '{\"state\":\"active\"}' && exit 1\necho \"{\\\"state\\\":\\\"$state\\\"}\"\n")
	testexec.Script(t, resume, "#!/bin/sh\ncat >/dev/null\necho sent >> \""+p.sends+"\"\n")
	w.cfg.Loop.Agent = config.Agent{Adapter: "process", Provider: "custom", Group: "example-group", Process: &config.Process{StatusCommand: []string{status}, ResumeCommand: []string{resume}, ExitCodes: codes}}
	return p
}

func (p processLoop) check(t *testing.T, mode string, at time.Duration) (Result, error) {
	t.Helper()
	if err := os.WriteFile(p.mode, []byte(mode), 0o600); err != nil {
		t.Fatal(err)
	}
	o := p.opts(t0.Add(at))
	o.NewAdapter = factory.New
	return Tick(context.Background(), p.cfg, o)
}

func (p processLoop) sent() int {
	b, _ := os.ReadFile(p.sends)
	return strings.Count(string(b), "sent\n")
}

func (p processLoop) records(t *testing.T) (state.File, control.File) {
	t.Helper()
	st, err := state.Load(p.dir)
	if err != nil {
		t.Fatal(err)
	}
	c, err := control.Load(p.dir)
	if err != nil {
		t.Fatal(err)
	}
	return st, c
}

func TestFailedStatusCommandLeavesAWorkingAgentAlone(t *testing.T) {
	p := newProcessLoop(t, nil)
	p.cfg.Loop.Report = &config.Report{Events: []string{"error", "recovered"}}
	if res, err := p.check(t, "active", 0); err != nil || res.State != "active" || res.Action != "none" {
		t.Fatalf("working: %+v %v", res, err)
	}
	const failing = 6
	p.probes = nil
	for i := 1; i <= failing; i++ {
		res, err := p.check(t, []string{"contradiction", "unreachable"}[i%2], time.Duration(i)*time.Hour)
		if err == nil || !strings.Contains(err.Error(), "exit status 1") || res.State != "unknown" || res.Action != "none" || res.Reason != "could not verify state; no action taken" || res.Handoff != nil || p.sent() != 0 {
			t.Fatalf("failing check %d: %+v %v, %d sends", i, res, err, p.sent())
		}
	}
	st, c := p.records(t)
	if st.FailedChecks != failing || !st.FailedSince.Equal(t0.Add(time.Hour)) || st.Reprompts != 0 || st.SendsRecorded != 0 || st.Target() != state.Primary || c.AwaitingUser {
		t.Fatalf("after the failures: %+v %+v", st, c)
	}
	if got := p.reportTypes(); got != "error" || len(p.probes) != 0 {
		t.Fatalf("reports %q, probes %v", got, p.probes)
	}
	if res, err := p.check(t, "active", failing*time.Hour+10*time.Minute); err != nil || res.State != "active" || res.Action != "none" || p.sent() != 0 {
		t.Fatalf("recovered: %+v %v, %d sends", res, err, p.sent())
	}
	if got := p.reportTypes(); got != "error,recovered" {
		t.Fatalf("reports after recovery %q", got)
	}
	if st, _ := p.records(t); st.FailedChecks != 0 || !st.FailedSince.IsZero() {
		t.Fatalf("the failure count survived a completed check: %+v", st)
	}
	if res, err := p.check(t, "idle", failing*time.Hour+20*time.Minute); err != nil || res.Action != "wake" || p.sent() != 1 {
		t.Fatalf("idle after recovery: %+v %v, %d sends", res, err, p.sent())
	}
}

func TestStatusExitMappedToUnknownKeepsReprompting(t *testing.T) {
	p := newProcessLoop(t, map[int]string{1: "unknown"})
	for i, want := range []string{"reprompt", "reprompt", "await_user"} {
		res, err := p.check(t, "unreachable", time.Duration(i)*time.Hour)
		if err != nil || res.State != "error" || res.ErrorClass != "unknown" || res.Action != want || res.Handoff != nil {
			t.Fatalf("check %d: %+v %v", i, res, err)
		}
	}
	if _, c := p.records(t); p.sent() != 2 || !c.AwaitingUser {
		t.Fatalf("%d sends, control %+v", p.sent(), c)
	}
}
