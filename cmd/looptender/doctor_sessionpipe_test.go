package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

type fakeSessionpipe struct {
	version string
	status  string
	pool    string
	calls   [][]string
}

func (f *fakeSessionpipe) run(_ context.Context, _ string, args []string, _ map[string]string, _ string) ([]byte, error) {
	f.calls = append(f.calls, args)
	switch strings.Join(args, " ") {
	case "--version":
		return []byte(f.version + "\n"), nil
	case "status --json":
		if f.status == "" {
			return nil, errors.New("exit status 1")
		}
		return []byte(f.status), nil
	case "pool --json":
		if f.pool == "" {
			return nil, errors.New("exit status 1")
		}
		return []byte(f.pool), nil
	}
	return nil, errors.New("unexpected command")
}

func sessionpipeStatusJSON(url string, tier int, maxTier string, paused string, hookState string) string {
	return `{"version":"0.18.2","machine":"example","state":"/example","config":"/example",` +
		`"harnesses":{"claude-code":[{"file":"~/.claude/settings.json","state":"` + hookState + `"}]},` +
		`"sinks":[{"name":"looptender","url":` + spQuote(url) + `,"tier":` + spItoa(tier) + `,"max_tier":` + maxTier + `,"pii":false,"tools":"all","control":false,"paused":` + paused + `,"pending_sessions":0}],` +
		`"timing":null,"update":null,"jobs":0}`
}

func spQuote(s string) string { b, _ := json.Marshal(s); return string(b) }
func spItoa(n int) string     { b, _ := json.Marshal(n); return string(b) }

func doctorSessionpipeChecks(t *testing.T, s *config.Sessionpipe, offline bool, f *fakeSessionpipe) map[string]doctorCheck {
	t.Helper()
	var r doctorReport
	doctorSessionpipe(context.Background(), &r, "agent.primary", s, offline, time.Second, f.run)
	out := map[string]doctorCheck{}
	for _, c := range r.Checks {
		out[c.ID] = c
		for _, private := range []string{s.EventsFile, filepath.Base(s.EventsFile), "FICTIONAL"} {
			if strings.Contains(c.Message+c.Fix, private) {
				t.Errorf("%s says %q", c.ID, private)
			}
		}
	}
	return out
}

func TestDoctorSessionpipeTarget(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "FICTIONAL-events.jsonl")
	s := &config.Sessionpipe{Session: "claude-code:8c132906-8c3f-4814-870a-afc3d05e1d2e", EventsFile: file, CLI: os.Args[0]}

	f := &fakeSessionpipe{version: "0.18.2", status: sessionpipeStatusJSON("file:/elsewhere/events.jsonl", 0, "null", "null", "current")}
	c := doctorSessionpipeChecks(t, s, false, f)
	if got := c["agent.primary.observed"]; got.Status != "ok" || !strings.Contains(got.Message, "never sends to, wakes, re-prompts or stops") {
		t.Errorf("observed: %+v", got)
	}
	if got := c["agent.primary.events_file"]; got.Status != "error" || !strings.Contains(got.Fix, "sessionpipe sink list") || strings.Contains(got.Fix, "sink add") {
		t.Errorf("a missing events file: %+v", got)
	}
	if got := c["agent.primary.sink"]; got.Status != "error" {
		t.Errorf("no sink for the file: %+v", got)
	}
	for _, call := range f.calls {
		if j := strings.Join(call, " "); j != "--version" && j != "status --json" && j != "pool --json" {
			t.Errorf("doctor ran sessionpipe %s", j)
		}
	}

	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		version, status string
		check, want     string
	}{
		"all well":       {"0.18.2", sessionpipeStatusJSON("file:"+file, 0, "null", "null", "current"), "agent.primary.sink", "ok"},
		"old version":    {"0.17.9", sessionpipeStatusJSON("file:"+file, 0, "null", "null", "current"), "agent.primary.version", "error"},
		"new version":    {"1.0.0", sessionpipeStatusJSON("file:"+file, 0, "null", "null", "current"), "agent.primary.version", "ok"},
		"tier 1":         {"0.18.2", sessionpipeStatusJSON("file:"+file, 1, "null", "null", "current"), "agent.primary.sink", "error"},
		"tier capped":    {"0.18.2", sessionpipeStatusJSON("file:"+file, 2, "0", "null", "current"), "agent.primary.sink", "ok"},
		"paused":         {"0.18.2", sessionpipeStatusJSON("file:"+file, 0, "null", `"2026-11-23T00:00:00Z"`, "current"), "agent.primary.sink", "warning"},
		"stale hooks":    {"0.18.2", sessionpipeStatusJSON("file:"+file, 0, "null", "null", "stale"), "agent.primary.hooks", "warning"},
		"no hooks":       {"0.18.2", strings.Replace(sessionpipeStatusJSON("file:"+file, 0, "null", "null", "current"), `"claude-code"`, `"codex"`, 1), "agent.primary.hooks", "error"},
		"no status":      {"0.18.2", "", "agent.primary.sink", "unavailable"},
		"odd status":     {"0.18.2", `{"sinks":"text"}`, "agent.primary.sink", "unavailable"},
		"odd version":    {"version FICTIONAL", sessionpipeStatusJSON("file:"+file, 0, "null", "null", "current"), "agent.primary.version", "unavailable"},
		"current hooks":  {"0.18.2", sessionpipeStatusJSON("file:"+file, 0, "null", "null", "current"), "agent.primary.hooks", "ok"},
		"version passes": {"0.18.0", sessionpipeStatusJSON("file:"+file, 0, "null", "null", "current"), "agent.primary.version", "ok"},
	} {
		t.Run(name, func(t *testing.T) {
			c := doctorSessionpipeChecks(t, s, false, &fakeSessionpipe{version: tc.version, status: tc.status})
			if got := c[tc.check]; got.Status != tc.want {
				t.Fatalf("%s: %+v, want %s", tc.check, got, tc.want)
			}
		})
	}

	f = &fakeSessionpipe{}
	c = doctorSessionpipeChecks(t, s, true, f)
	if len(f.calls) != 0 || c["agent.primary.version"].Status != "unavailable" || c["agent.primary.sink"].Status != "unavailable" {
		t.Errorf("offline ran %v: %+v", f.calls, c)
	}
	missing := *s
	missing.CLI = filepath.Join(dir, "absent-sessionpipe")
	c = doctorSessionpipeChecks(t, &missing, false, &fakeSessionpipe{})
	if c["agent.primary.cli"].Status != "warning" || c["agent.primary.events_file"].Status == "" {
		t.Errorf("no command: %+v", c)
	}
}

func TestDoctorSessionpipeFilePrivacy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix mode bits; Windows reports the DACL check instead")
	}
	for _, tc := range []struct {
		folder, file os.FileMode
		linked       bool
		want, text   string
	}{
		{0o755, 0o600, false, "ok", "file mode excludes group and other read or write access. Check access lists"},
		{0o700, 0o600, false, "ok", "file mode excludes group and other read or write access. Check access lists"},
		{0o755, 0o644, false, "warning", "Other users can read"},
		{0o750, 0o644, false, "warning", "Other users can read"},
		{0o701, 0o644, false, "warning", "Other users can read"},
		{0o700, 0o644, false, "ok", "folder mode excludes other accounts. Check access lists"},
		{0o700, 0o640, false, "ok", "folder mode excludes other accounts. Check access lists"},
		{0o755, 0o664, false, "error", "Other users can write"},
		{0o700, 0o664, false, "error", "Other users can write"},
		{0o700, 0o602, false, "error", "Other users can write"},
		{0o755, 0o644, true, "warning", "Other users can read"},
		{0o700, 0o644, true, "ok", "folder mode excludes other accounts. Check access lists"},
	} {
		folder := filepath.Join(t.TempDir(), "events")
		if err := os.Mkdir(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(folder, "events.jsonl")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(file, tc.file); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(folder, tc.folder); err != nil {
			t.Fatal(err)
		}
		path := file
		if tc.linked {
			private := filepath.Join(t.TempDir(), "private")
			if err := os.Mkdir(private, 0o700); err != nil {
				t.Fatal(err)
			}
			path = filepath.Join(private, "events.jsonl")
			if err := os.Symlink(file, path); err != nil {
				t.Fatal(err)
			}
		}
		var r doctorReport
		doctorSessionpipeFile(&r, "f", path)
		if len(r.Checks) != 1 || r.Checks[0].Status != tc.want || !strings.Contains(r.Checks[0].Message, tc.text) {
			t.Errorf("folder %o, file %o, linked %t: %+v, want %s with %q", tc.folder, tc.file, tc.linked, r.Checks, tc.want, tc.text)
		}
	}
}

func TestSessionpipePathsAndVersions(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	if !sameSessionpipePath("~/example/events.jsonl", filepath.Join(home, "example", "events.jsonl")) {
		t.Error("a sink path under ~ does not match")
	}
	if sameSessionpipePath("events.jsonl", filepath.Join(home, "events.jsonl")) {
		t.Error("a relative sink path matched")
	}
	for v, before := range map[string]bool{"0.17.12": true, "0.18.0": false, "0.18.0-beta.1": false, "0.19.0": false, "1.0.0": false, "0.9.9": true} {
		if versionBefore(v, sessionpipeMinVersion) != before {
			t.Errorf("%s before %s: want %v", v, sessionpipeMinVersion, before)
		}
	}
}

func TestDoctorCommandOnAnObservedTarget(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "looptender.yaml")
	body := "version: 1\nloop:\n  name: example-observed\n  state_dir: state\n  adapter: sessionpipe\n  sessionpipe:\n    session: codex:01a10860-a43f-7ce2-b12f-a7911ae8a880\n    events_file: events.jsonl\n    cli: " + spQuote(filepath.Join(dir, "absent")) + "\n"
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	run(context.Background(), []string{"doctor", "-c", cfg, "--offline", "--json"}, &out, &errOut)
	var r struct {
		Checks []doctorCheck `json:"checks"`
	}
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatalf("%v\n%s\n%s", err, out.String(), errOut.String())
	}
	seen := map[string]doctorCheck{}
	for _, c := range r.Checks {
		seen[c.ID] = c
	}
	if seen["agent.primary.observed"].Status != "ok" || seen["agent.primary.events_file"].Status != "error" {
		t.Fatalf("checks: %+v", seen)
	}
}

func TestDoctorSessionpipeAskStatus(t *testing.T) {
	const (
		on      = "  ask: on\n"
		off     = "  ask: off (`sessionpipe ask on` turns it on)\n"
		running = "  daemon: running (pid 1, 0.22.1)\n"
		stopped = "  daemon: not running (`sessionpipe ask on` installs it as a service)\n"
		blocked = "  daemon: not reachable from here (permission denied on its socket). this command was stopped on its way to this computer's background service\n"
		rest    = "  agents: claude-code\n  folders: /x\n"
	)
	for name, tc := range map[string]struct {
		out    string
		err    error
		status string
		words  string
	}{
		"on and running":                     {on + running + rest, nil, "ok", "Wakes are on"},
		"off":                                {off + running, nil, "error", "asking is off"},
		"off and no daemon":                  {off + stopped + rest, nil, "error", "asking is off"},
		"no daemon":                          {on + stopped, nil, "error", "is not running"},
		"blocked by a sandbox":               {on + blocked + rest, nil, "unavailable", "permission denied on its socket"},
		"failed":                             {"", errors.New("exit status 1"), "unavailable", "failed, timed out"},
		"capitals and no indent":             {"Ask: ON\nDaemon: Running (pid 1, 0.23.0)\n", nil, "ok", "Wakes are on"},
		"spaces round the colon":             {"ask :  on\ndaemon :  running\n", nil, "ok", "Wakes are on"},
		"a tick before each line":            {"  ✓ ask: on\n  ✓ daemon: running (pid 1, 0.23.0)\n", nil, "ok", "Wakes are on"},
		"colour codes":                       {"\x1b[32m  ask: on\x1b[0m\n\x1b[32m  daemon: running\x1b[0m (pid 1)\n", nil, "ok", "Wakes are on"},
		"carriage returns":                   {"  ask: on\r\n  daemon: running (pid 1, 0.23.0)\r\n", nil, "ok", "Wakes are on"},
		"a note after on":                    {"  ask: on (since today)\n" + running, nil, "ok", "Wakes are on"},
		"lines in another order":             {rest + running + on, nil, "ok", "Wakes are on"},
		"off with a full stop":               {"ask: off.\n" + running, nil, "error", "asking is off"},
		"not running, reworded after":        {on + "  daemon: not running; start it with sessionpipe control run\n", nil, "error", "is not running"},
		"odd page":                           {"something else\n", nil, "unavailable", "unrecognized page"},
		"empty page":                         {"", nil, "unavailable", "unrecognized page"},
		"on with no daemon line":             {on + rest, nil, "unavailable", "unrecognized page"},
		"running with no ask line":           {running + rest, nil, "unavailable", "unrecognized page"},
		"on and off both":                    {on + off + running, nil, "unavailable", "unrecognized page"},
		"running and not running both":       {on + running + stopped, nil, "unavailable", "unrecognized page"},
		"an unknown ask word":                {"  ask: paused\n" + running, nil, "unavailable", "unrecognized page"},
		"an unknown ask word after a known":  {on + "  ask: paused\n" + running, nil, "unavailable", "unrecognized page"},
		"on hold":                            {"  ask: on hold\n" + running, nil, "unavailable", "unrecognized page"},
		"an unknown daemon word":             {on + "  daemon: starting\n", nil, "unavailable", "unrecognized page"},
		"running late":                       {on + "  daemon: running late\n", nil, "unavailable", "unrecognized page"},
		"not quite running":                  {on + "  daemon: not quite running\n", nil, "unavailable", "unrecognized page"},
		"another key that ends in ask":       {"  task: on\n" + running, nil, "unavailable", "unrecognized page"},
		"the words in a folder line":         {"  folders: /x/ask: on\n" + running, nil, "unavailable", "unrecognized page"},
		"prose that mentions both":           {"asking is on and the daemon is running\n", nil, "unavailable", "unrecognized page"},
		"json instead of the page":           {`{"ask":"on","daemon":"running"}` + "\n", nil, "unavailable", "unrecognized page"},
		"off with an unknown daemon word":    {off + "  daemon: starting\n", nil, "unavailable", "unrecognized page"},
		"no daemon with an unknown ask word": {"  ask: paused\n" + stopped, nil, "unavailable", "unrecognized page"},
	} {
		var r doctorReport
		doctorSessionpipeAsk(&r, "agent.primary.send", []byte(tc.out), tc.err)
		if len(r.Checks) != 1 || r.Checks[0].Status != tc.status || !strings.Contains(r.Checks[0].Message, tc.words) || strings.Contains(r.Checks[0].Message+r.Checks[0].Fix, "/x") {
			t.Errorf("%s: %+v, want %s with %q", name, r.Checks, tc.status, tc.words)
		}
	}
}

func TestSessionpipeOutstandingWakeShows(t *testing.T) {
	stateDir := t.TempDir()
	target := filepath.Join(stateDir, "targets", "primary")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(started time.Time, outcome string) {
		b, _ := json.Marshal(map[string]any{"pid": os.Getpid(), "startedAt": started, "outcome": outcome})
		if err := os.WriteFile(filepath.Join(target, "sessionpipe-ask.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	write(now.Add(-2*time.Hour), "delivering")
	pw := pendingSessionpipeWake(stateDir, "primary", config.Sessionpipe{}, now, time.Hour)
	if pw == nil || pw.ForSeconds < 7000 || !strings.Contains(pw.Text, "has been running since") {
		t.Fatalf("pending wake: %+v", pw)
	}
	var r doctorReport
	doctorSessionpipeWake(&r, "agent.primary.wake", stateDir, config.Sessionpipe{}, now, time.Hour)
	if r.Checks[0].Status != "warning" || !strings.Contains(r.Checks[0].Message, "2h0m0s") {
		t.Fatalf("doctor: %+v", r.Checks)
	}
	write(now.Add(-time.Minute), "delivering")
	r = doctorReport{}
	doctorSessionpipeWake(&r, "agent.primary.wake", stateDir, config.Sessionpipe{}, now, time.Hour)
	if r.Checks[0].Status != "ok" || !strings.Contains(r.Checks[0].Message, "being answered") {
		t.Fatalf("a short wake: %+v", r.Checks)
	}
	write(now.Add(-time.Minute), "answered")
	if pendingSessionpipeWake(stateDir, "primary", config.Sessionpipe{}, now, time.Hour) != nil {
		t.Fatal("an answered wake shows as pending")
	}
	write(now.Add(-25*time.Hour), "delivering")
	if pendingSessionpipeWake(stateDir, "primary", config.Sessionpipe{}, now, time.Hour) != nil {
		t.Fatal("a wake over a day old holds the next one back")
	}
}

func TestSessionpipeHeldWakeShows(t *testing.T) {
	stateDir := t.TempDir()
	target := filepath.Join(stateDir, "targets", "primary")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	b, _ := json.Marshal(map[string]any{"startedAt": now.Add(-10 * time.Minute), "outcome": "refused", "code": "ask_off"})
	if err := os.WriteFile(filepath.Join(target, "sessionpipe-ask.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	pw := pendingSessionpipeWake(stateDir, "primary", config.Sessionpipe{}, now, time.Hour)
	if pw == nil || !pw.Held || pw.Code != "ask_off" || !strings.Contains(pw.Text, "last wake refused: ask_off, next attempt after ") {
		t.Fatalf("held wake: %+v", pw)
	}
	var r doctorReport
	doctorSessionpipeWake(&r, "agent.primary.wake", stateDir, config.Sessionpipe{}, now, time.Hour)
	if r.Checks[0].Status != "warning" || !strings.Contains(r.Checks[0].Message, "The next wake is held: last wake refused: ask_off") || !strings.Contains(r.Checks[0].Fix, "sessionpipe ask on") {
		t.Fatalf("doctor: %+v", r.Checks)
	}
	if pendingSessionpipeWake(stateDir, "primary", config.Sessionpipe{}, now.Add(time.Hour), time.Hour) != nil {
		t.Fatal("still held after the interval")
	}
}

func TestDoctorSessionpipePoolStatus(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		out     string
		err     error
		status  string
		wantSub string
	}{
		"off":        {`{"on":false,"listening":false,"port":0,"accounts":[]}`, nil, "ok", "pool is off"},
		"down":       {`{"on":true,"listening":false,"port":47812,"accounts":[{"label":"FICTIONAL-LABEL","email":"a@example.com","enabled":true,"status":"ready"}]}`, nil, "error", "connection refused"},
		"ready":      {`{"on":true,"listening":true,"port":47812,"accounts":[{"label":"FICTIONAL-LABEL","email":"a@example.com","enabled":true,"status":"ready","current":true},{"enabled":true,"status":"limited"}]}`, nil, "ok", "1 of 2 enabled accounts ready"},
		"exhausted":  {`{"on":true,"listening":true,"port":47812,"accounts":[{"enabled":true,"status":"limited","until":"2026-11-25T13:00:00Z"}]}`, nil, "warning", "none ready"},
		"degraded":   {`{"on":true,"listening":true,"port":47812,"accounts":[{"enabled":true,"status":"error"}]}`, nil, "warning", "1 enabled accounts in error"},
		"empty":      {`{"on":true,"listening":true,"port":47812,"accounts":[]}`, nil, "warning", "no enabled accounts"},
		"bad shape":  {`{"other":true}`, nil, "unavailable", "raw output is withheld"},
		"cli failed": {"", errors.New("exit status 1"), "unavailable", "raw output is withheld"},
	} {
		t.Run(name, func(t *testing.T) {
			var r doctorReport
			doctorSessionpipePool(&r, "agent.primary.pool", []byte(tc.out), tc.err, now)
			if len(r.Checks) != 1 || r.Checks[0].Status != tc.status || !strings.Contains(r.Checks[0].Message, tc.wantSub) {
				t.Fatalf("got %+v, want status %s containing %q", r.Checks, tc.status, tc.wantSub)
			}
			for _, secret := range []string{"FICTIONAL-LABEL", "example.com"} {
				if strings.Contains(r.Checks[0].Message+r.Checks[0].Fix, secret) {
					t.Fatalf("pool check leaked %q: %+v", secret, r.Checks[0])
				}
			}
		})
	}
}

func TestSessionpipeWakeHoldRuntimeDisplayParity(t *testing.T) {
	for _, name := range []string{"valid", "foreign-session", "foreign-harness", "missing", "legacy2", "legacy3", "invalid", "stale", "backlog", "uncertain"} {
		t.Run(name, func(t *testing.T) {
			cfg, err := config.Load(registryConfig(t))
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(cfg.Loop.StateDir, "targets", "primary")
			events := filepath.Join(t.TempDir(), "events.jsonl")
			now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
			target := config.Sessionpipe{Session: "claude-code:fictional-parity", EventsFile: events, Send: config.SessionpipeSendWakeOnly}
			event := map[string]any{"protocol": 1, "tier": 0, "type": "turn.ended", "time": now.Add(-time.Minute).Format(time.RFC3339Nano), "harness": map[string]any{"name": "claude-code"}, "session": map[string]any{"id": "fictional-parity", "seq": 1}, "data": map[string]any{"reason": "stop"}}
			b, _ := json.Marshal(event)
			if err := os.WriteFile(events, append(b, '\n'), 0600); err != nil {
				t.Fatal(err)
			}
			reader := sessionpipe.New(target, dir)
			reader.CheckAt(now)
			if _, err := reader.Observe(t.Context()); err != nil {
				t.Fatal(err)
			}
			askPath := filepath.Join(dir, "sessionpipe-ask.json")
			b, _ = json.Marshal(map[string]any{"startedAt": now.Add(-2 * time.Minute), "outcome": "refused", "code": "ask_off"})
			if err := os.WriteFile(askPath, b, 0600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, sessionpipe.ReadStateFile)
			b, err = os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var saved map[string]any
			if err := json.Unmarshal(b, &saved); err != nil {
				t.Fatal(err)
			}
			switch name {
			case "foreign-session":
				target.Session = "claude-code:another-example"
			case "foreign-harness":
				target.Session = "codex:fictional-parity"
			case "legacy2":
				saved["version"] = 2
				delete(saved, "binding")
			case "legacy3":
				saved["version"] = 3
				delete(saved, "binding")
			case "stale":
				saved["lastAt"] = now.Add(-24 * time.Hour)
			case "backlog":
				saved["size"] = saved["size"].(float64) + 1
			case "uncertain":
				saved["attentionOverflow"] = true
			}
			b, _ = json.Marshal(saved)
			if name == "invalid" {
				b = []byte("{")
			}
			if err := os.WriteFile(path, b, 0600); err != nil {
				t.Fatal(err)
			}
			if name == "missing" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := os.ReadFile(path)
			askBefore, _ := os.ReadFile(askPath)
			cfg.Loop.Agent = config.Agent{Adapter: config.SessionpipeAdapter, Sessionpipe: &target}
			cfg.Loop.Adapter = config.SessionpipeAdapter
			cfg.Loop.Progress.MinWakeInterval.Duration = time.Hour
			if err := os.Remove(events); err != nil {
				t.Fatal(err)
			}
			for _, at := range []time.Time{now, now.Add(58 * time.Minute)} {
				want := name != "valid" && at.Equal(now)
				held, _, _, _ := sessionpipe.WakeHold(dir, target, at, time.Hour)
				pw := pendingSessionpipeWake(cfg.Loop.StateDir, "primary", target, at, time.Hour)
				var report doctorReport
				doctorSessionpipeWake(&report, "agent.primary.wake", cfg.Loop.StateDir, target, at, time.Hour)
				status, err := readStatus(t.Context(), cfg, at, time.Minute, func(context.Context, string, string, bool) daemonStatus { return daemonStatus{State: "skipped"} })
				if err != nil {
					t.Fatal(err)
				}
				if held != want || (pw != nil) != want || (status.SessionpipeWake != nil) != want || (report.Checks[0].Status == "warning") != want {
					t.Fatalf("parity at %s want held=%v runtime=%v helper=%+v status=%+v doctor=%+v", at, want, held, pw, status.SessionpipeWake, report.Checks)
				}
			}
			after, _ := os.ReadFile(path)
			askAfter, _ := os.ReadFile(askPath)
			if !bytes.Equal(before, after) || !bytes.Equal(askBefore, askAfter) {
				t.Fatal("projection mutated records")
			}
		})
	}
}

func TestDoctorSessionpipeSessionCheck(t *testing.T) {
	const id = "8c132906-8c3f-4814-870a-afc3d05e1d2e"
	now := time.Now().UTC()
	event := func(typ string, seq int, data string) string {
		return `{"protocol":1,"id":"01JD0000000000000000000000","type":"` + typ + `","time":"` + now.Format("2006-01-02T15:04:05.000Z") +
			`","tier":0,"harness":{"name":"claude-code","version":"2.1.0"},"session":{"id":"` + id + `","seq":` + spItoa(seq) +
			`,"machine":"example-machine"},"privacy":{"rulesets":[],"pii":false},"data":` + data + "}\n"
	}
	started, ended := event("session.started", 1, `{"source":"startup"}`), event("session.ended", 2, `{"reason":"other"}`)
	again, working := event("session.started", 3, `{"source":"resume"}`), event("turn.started", 4, `{"turn_id":"turn-1","submitted_by":"user"}`)
	t.Run("closed with restriction before holding check", func(t *testing.T) {
		dir := t.TempDir()
		cfg := config.Sessionpipe{Session: "codex:" + id, EventsFile: filepath.Join(dir, "events.jsonl"), LimitsFile: filepath.Join(dir, "limits.jsonl")}
		for tier, path := range []string{cfg.EventsFile, cfg.LimitsFile} {
			data := `{"reason":"error"}`
			if tier == 1 {
				data = `{"reason":"error","error":"cyber_policy"}`
			}
			lines := started + event("turn.ended", 2, data) + event("session.ended", 3, `{"reason":"other"}`)
			lines = strings.ReplaceAll(lines, "claude-code", "codex")
			lines = strings.ReplaceAll(lines, `"tier":0`, `"tier":`+spItoa(tier))
			if err := os.WriteFile(path, []byte(lines), 0600); err != nil {
				t.Fatal(err)
			}
		}
		r := doctorReport{ControlState: "enabled"}
		doctorSessionpipeSession(t.Context(), &r, "agent.primary.session", filepath.Join(dir, "state"), cfg)
		if len(r.Checks) != 1 || r.Checks[0].Status != "warning" || !strings.Contains(r.Checks[0].Message, "restriction") || strings.Contains(r.Checks[0].Fix, "by itself") {
			t.Fatalf("checks %+v", r.Checks)
		}
	})
	for _, c := range []struct {
		name          string
		events        string
		control       string
		status, words string
	}{
		{"no event yet", "", "enabled", "unavailable", "state is unknown now"},
		{"started", started, "enabled", "ok", "reads between turns now"},
		{"working", started + working, "enabled", "ok", "reads working now"},
		{"ended, not held", started + ended, "enabled", "warning", "The chat is closed. The loop is not held"},
		{"closed with paused", started + ended, "paused", "warning", "Reopening it does not change the loop controls"},
		{"closed with stop requested", started + ended, "stop requested", "warning", "Reopening it does not change the loop controls"},
		{"closed with disabled", started + ended, "disabled", "warning", "Reopening it does not change the loop controls"},
		{"closed with completed", started + ended, "completed", "warning", "Reopening it does not change the loop controls"},
		{"closed with superseded", started + ended, "superseded", "warning", "Reopening it does not change the loop controls"},
		{"closed with unreadable controls", started + ended, "", "warning", "Reopening it does not change the loop controls"},
		{"ended and held", started + ended, "awaiting user", "warning", "has not started again, and the loop is held"},
		{"started again while held", started + ended + again, "awaiting user", "warning", "reads between turns now, but the loop is held for a person"},
		{"started again after a resume", started + ended + again, "enabled", "ok", "reads between turns now"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "events.jsonl")
			if err := os.WriteFile(file, []byte(c.events), 0o600); err != nil {
				t.Fatal(err)
			}
			r := doctorReport{ControlState: c.control}
			doctorSessionpipeSession(t.Context(), &r, "agent.primary.session", filepath.Join(dir, "state"), config.Sessionpipe{Session: "claude-code:" + id, EventsFile: file})
			if len(r.Checks) != 1 || r.Checks[0].Status != c.status || !strings.Contains(r.Checks[0].Message, c.words) {
				t.Fatalf("checks %+v, want one [%s] with %q", r.Checks, c.status, c.words)
			}
			if strings.Contains(r.Checks[0].Message+r.Checks[0].Fix, dir) {
				t.Errorf("the check prints the events file's folder: %+v", r.Checks[0])
			}
			if _, err := os.Stat(filepath.Join(dir, "state")); !os.IsNotExist(err) {
				t.Errorf("the check wrote under the state folder (stat error %v)", err)
			}
		})
	}
}

func TestSessionpipeWakeAnsweredByACopyShowsUntilAPersonResumes(t *testing.T) {
	stateDir := t.TempDir()
	if err := state.Save(stateDir, state.File{}); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(stateDir, "targets", "primary")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	b, _ := json.Marshal(map[string]any{"startedAt": now.Add(-20 * time.Minute), "endedAt": now.Add(-10 * time.Minute), "outcome": "copy"})
	if err := os.WriteFile(filepath.Join(target, "sessionpipe-ask.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{now, now.Add(72 * time.Hour)} {
		pw := pendingSessionpipeWake(stateDir, "primary", config.Sessionpipe{}, at, time.Hour)
		if pw == nil || !pw.Held || pw.Outcome != "copy" || pw.Code != "" || pw.Until != nil || pw.Text != supervise.WakeCopyReason {
			t.Fatalf("at %s the wake reads %+v, want held as answered by a copy with no time", at, pw)
		}
		shown, err := json.Marshal(pw)
		if err != nil || strings.Contains(string(shown), `"until"`) {
			t.Fatalf("status JSON %s %v, want no until", shown, err)
		}
		studio := studioSessionpipeWakeOf(pw)
		if !studio.Held || studio.Outcome != "copy" || studio.Until != nil || studio.Text != supervise.WakeCopyReason {
			t.Fatalf("Studio shows %+v", studio)
		}
		var r doctorReport
		doctorSessionpipeWake(&r, "agent.primary.wake", stateDir, config.Sessionpipe{}, at, time.Hour)
		if r.Checks[0].Status != "warning" || !strings.Contains(r.Checks[0].Message, "answered by a copy") || !strings.Contains(r.Checks[0].Fix, "looptender resume") || strings.Contains(r.Checks[0].Fix, "ask_off") {
			t.Fatalf("doctor: %+v", r.Checks)
		}
	}
	for _, want := range []string{"answered by a copy", "not in the session", "next turn", "a person resumes", "nothing is ever sent to the copy"} {
		if !strings.Contains(supervise.WakeCopyReason, want) {
			t.Errorf("the reason %q does not say %q", supervise.WakeCopyReason, want)
		}
	}
	if err := releaseCopyHold(stateDir, func() bool { return false }); err != nil {
		t.Fatal(err)
	}
	if pw := pendingSessionpipeWake(stateDir, "primary", config.Sessionpipe{}, now, time.Hour); pw == nil || !pw.Held {
		t.Fatalf("a resume that is not a person's released the hold: %+v", pw)
	}
	if err := releaseCopyHold(stateDir, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	if pw := pendingSessionpipeWake(stateDir, "primary", config.Sessionpipe{}, now, time.Hour); pw != nil {
		t.Fatalf("after a person's resume the wake still reads %+v", pw)
	}
	var r doctorReport
	doctorSessionpipeWake(&r, "agent.primary.wake", stateDir, config.Sessionpipe{}, now, time.Hour)
	if r.Checks[0].Status != "ok" {
		t.Fatalf("doctor after a person's resume: %+v", r.Checks)
	}
}
