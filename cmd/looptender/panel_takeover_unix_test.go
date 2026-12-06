//go:build darwin || linux

package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
)

// Every test here uses a fixture registry and a private panel directory of
// its own; none reads or changes a person's panel or live state.

func takeoverState(t *testing.T) *panelState {
	t.Helper()
	s, err := newPanelState(1, time.Hour, func() time.Time { return dockNow })
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func takeoverDir(t *testing.T) string {
	t.Helper()
	dir, err := panelDirectory(filepath.Join(panelShortDir(t), "panel"))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func takeoverRec(authority string, mode int) panelRecord {
	return panelRecord{SchemaVersion: 1, PID: 4242, Port: 1, StartedAt: dockNow.Add(-time.Hour), IdleSeconds: 3600,
		Instance: strings.Repeat("ab", 16), Version: "v0.0.0-fixture", BuildAuthority: authority,
		Controls: mode == panelControlsMode, Changes: mode == panelFullMode}
}

// The server's own rule: only an idle panel an agent started yields, and only
// to an opener the system shows is a person's. A person's panel never yields,
// to anyone.
func TestPanelYieldRules(t *testing.T) {
	cases := []struct {
		name      string
		rec       panelRecord
		peerAgent bool
		inFlight  int64
		busy      bool
		noDir     bool
		want      string // "" for a takeover
	}{
		{name: "idle agent panel, person opener", rec: takeoverRec("agent", panelControlsMode)},
		{name: "idle agent panel with changes, person opener", rec: takeoverRec("agent", panelFullMode)},
		{name: "person panel, person opener", rec: takeoverRec("person", panelControlsMode), want: panelTakeoverPersonPanel},
		{name: "person panel, agent opener", rec: takeoverRec("person", panelFullMode), peerAgent: true, want: panelTakeoverPersonPanel},
		{name: "panel with no recorded authority", rec: takeoverRec("", panelControlsMode), want: panelTakeoverPersonPanel},
		{name: "agent panel, agent opener", rec: takeoverRec("agent", panelControlsMode), peerAgent: true, want: panelTakeoverAgentPeer},
		{name: "read-only agent panel", rec: takeoverRec("agent", panelReadOnly), want: panelTakeoverReadOnly},
		{name: "change request in flight", rec: takeoverRec("agent", panelControlsMode), inFlight: 1, want: panelTakeoverBusy},
		{name: "sign-in running", rec: takeoverRec("agent", panelFullMode), busy: true, want: panelTakeoverBusy},
		{name: "nowhere to record it", rec: takeoverRec("agent", panelControlsMode), noDir: true, want: panelTakeoverUnrecorded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := takeoverState(t)
			s.inFlight.Store(tc.inFlight)
			dir := takeoverDir(t)
			yieldDir := dir
			if tc.noDir {
				yieldDir = ""
			}
			ok, why := panelYield(s, tc.rec, tc.peerAgent, func() bool { return tc.busy }, yieldDir)
			if tc.want != "" {
				if ok || why != tc.want {
					t.Fatalf("got %v %q, want refusal %q", ok, why, tc.want)
				}
				if s.closing.Load() {
					t.Fatal("a refused takeover left the panel refusing changes")
				}
				if _, err := os.Lstat(filepath.Join(dir, panelTakeoverName)); !os.IsNotExist(err) {
					t.Fatalf("a refused takeover was recorded: %v", err)
				}
				return
			}
			if !ok || why != "" || !s.closing.Load() {
				t.Fatalf("got %v %q closing=%v, want a takeover", ok, why, s.closing.Load())
			}
			got, found := readPanelTakeover(dir)
			mode := "controls"
			if tc.rec.Changes {
				mode = "all"
			}
			want := panelTakeoverRecord{SchemaVersion: 1, At: dockNow.UTC().Truncate(time.Second), By: "person",
				Replaced: panelTakeoverReplaced{Instance: tc.rec.Instance, StartedAt: tc.rec.StartedAt, Mode: mode, BuildAuthority: "agent", Version: "v0.0.0-fixture"}}
			if !found || !got.At.Equal(want.At) || !got.Replaced.StartedAt.Equal(want.Replaced.StartedAt) {
				t.Fatalf("record %+v %v", got, found)
			}
			got.At, got.Replaced.StartedAt, want.At, want.Replaced.StartedAt = time.Time{}, time.Time{}, time.Time{}, time.Time{}
			if got != want {
				t.Fatalf("record %+v, want %+v", got, want)
			}
			// Once accepted, a second takeover is refused rather than
			// recorded twice.
			if again, _ := panelYield(s, tc.rec, false, nil, dir); again {
				t.Fatal("a second takeover was accepted")
			}
		})
	}
}

// The ordering between a takeover and a change request: whichever comes
// second sees the other. A request counted before the takeover makes it
// refuse; a takeover accepted first leaves closing set for the request.
func TestPanelYieldSeesRequestCountedFirst(t *testing.T) {
	s := takeoverState(t)
	dir := takeoverDir(t)
	s.inFlight.Add(1)
	if ok, why := panelYield(s, takeoverRec("agent", panelControlsMode), false, nil, dir); ok || why != panelTakeoverBusy {
		t.Fatalf("%v %q", ok, why)
	}
	s.inFlight.Add(-1)
	if ok, _ := panelYield(s, takeoverRec("agent", panelControlsMode), false, nil, dir); !ok || !s.closing.Load() {
		t.Fatal("an idle panel did not yield")
	}
}

// A running agent-started panel in this process, taken over through its real
// socket by a person's opener: it records the takeover and stops.
func TestPanelTakeOverStopsIdleAgentPanel(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "thr_example_agent")
	dir, rec, _ := panelServeInProcessMode(t, time.Hour, false, true)
	if rec.BuildAuthority != "agent" {
		t.Fatalf("fixture panel authority %q", rec.BuildAuthority)
	}
	asPerson(t)
	withPeer(t, false)
	got, err := panelTakeOverAt(env{ctx: context.Background(), stdout: io.Discard, stderr: io.Discard}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Replaced.Instance != rec.Instance || got.Replaced.Mode != "controls" || got.By != "person" {
		t.Fatalf("%+v", got)
	}
	if panelServerHeld(dir) {
		t.Fatal("the agent's panel is still running")
	}
	info, err := os.Lstat(filepath.Join(dir, panelTakeoverName))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("takeover record: %v %v", info, err)
	}
}

// An agent's opener is refused, whatever it declares: the system's view of
// the connecting process decides, and the panel keeps running.
func TestPanelTakeOverRefusedForAgentOpener(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "thr_example_agent")
	dir, rec, _ := panelServeInProcessMode(t, time.Hour, false, true)
	asPerson(t) // the client declares a person
	withPeer(t, true)
	if _, err := panelTakeOverAt(env{ctx: context.Background(), stdout: io.Discard, stderr: io.Discard}, dir); err == nil || !strings.Contains(err.Error(), "only a person's opener") {
		t.Fatalf("got %v", err)
	}
	if now, ok := panelLive(context.Background(), dir); !ok || now != rec {
		t.Fatal("a refused takeover stopped or replaced the panel")
	}
	if _, err := os.Lstat(filepath.Join(dir, panelTakeoverName)); !os.IsNotExist(err) {
		t.Fatalf("a refused takeover was recorded: %v", err)
	}
}

// A person's panel is never taken over: not by an agent, and not by a raw
// socket request that the system even shows as a person's.
func TestPanelTakeOverNeverReplacesPersonPanel(t *testing.T) {
	asPerson(t)
	dir, rec, _ := panelServeInProcessMode(t, time.Hour, false, true)
	if rec.BuildAuthority != "person" {
		t.Fatalf("fixture panel authority %q", rec.BuildAuthority)
	}
	for _, peerAgent := range []bool{true, false} {
		withPeer(t, peerAgent)
		if _, err := panelControl(context.Background(), dir, panelRequest{Op: "takeover", CallerKind: "person"}); err == nil || err.Error() != panelTakeoverPersonPanel {
			t.Fatalf("peer agent %v: %v", peerAgent, err)
		}
	}
	t.Setenv("BB_THREAD_ID", "thr_example_agent")
	if _, err := panelTakeOverAt(env{ctx: context.Background(), stdout: io.Discard, stderr: io.Discard}, dir); err == nil {
		t.Fatal("an agent's opener was let through the client check")
	}
	if now, ok := panelLive(context.Background(), dir); !ok || now != rec {
		t.Fatal("the person's panel was stopped or replaced")
	}
}

// withoutAgentEnv is the environment of a person's terminal: no BB thread
// or supervisor marker at all, not even empty.
func withoutAgentEnv(in []string) []string {
	var out []string
	for _, kv := range in {
		name, _, _ := strings.Cut(kv, "=")
		agent := false
		for _, m := range completionMarkers {
			agent = agent || name == m
		}
		if !agent && name != "BB_THREAD_ID" && name != control.SupervisedLoopVar {
			out = append(out, kv)
		}
	}
	return out
}

// The command, end to end with the real background process and the real
// peer check. Whether the opener counts as a person depends on what runs
// this test: under an agent (a BB thread) its parents carry the marker and
// the takeover must be refused, leaving the agent's panel; elsewhere (CI) it
// must take over. Either way an agent then never takes over the person's
// panel. TestPanelTakeOverStopsIdleAgentPanel covers the takeover with the
// peer check fixed.
func TestPanelPersonOpenTakesOverIdleAgentPanel(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "thr_example_agent")
	proc := newPanelProcessWorld(t)
	if code, out, errs := proc.open("--no-open"); code != exitOK {
		t.Fatalf("agent open: %d %s %s", code, out, errs)
	}
	agentRec := proc.record()
	if agentRec.BuildAuthority != "agent" {
		t.Fatalf("fixture panel authority %q", agentRec.BuildAuthority)
	}
	agentEnv := proc.env
	proc.env = withoutAgentEnv(proc.env)
	underAgent := peerChainAgent(systemPeerProcess{}, os.Getpid(), os.Getuid())
	code, out, errs := proc.open("--no-open")
	if underAgent {
		if code != exitFailed || !strings.Contains(errs, "was not taken over") || !strings.Contains(errs, "only a person's opener") {
			t.Fatalf("opener under an agent: %d %s %s", code, out, errs)
		}
		if proc.record() != agentRec {
			t.Fatal("a refused takeover replaced the agent's panel")
		}
		return
	}
	if code != exitOK || !strings.Contains(out, "Took over from the panel an agent started") {
		t.Fatalf("person open: %d %s %s", code, out, errs)
	}
	personRec := proc.record()
	if personRec.BuildAuthority != "person" || personRec.Instance == agentRec.Instance {
		t.Fatalf("after takeover %+v", personRec)
	}
	if got, ok := readPanelTakeover(proc.dir); !ok || got.Replaced.Instance != agentRec.Instance {
		t.Fatalf("takeover record %+v %v", got, ok)
	}
	proc.env = agentEnv
	if code, out, errs := proc.open("--no-open"); code != exitFailed || !strings.Contains(errs, "caller authority differs") {
		t.Fatalf("agent against the person's panel: %d %s %s", code, out, errs)
	}
	if proc.record() != personRec {
		t.Fatal("an agent replaced the person's panel")
	}
}
