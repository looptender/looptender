//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prbacklog"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
)

func mustRunHere(t *testing.T, args ...string) string {
	t.Helper()
	var out, errs bytes.Buffer
	if code := run(context.Background(), args, &out, &errs); code != exitOK {
		t.Fatalf("this build's %v exited %d: %s %s", args, code, out.String(), errs.String())
	}
	return out.String()
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func expectRelease(t *testing.T, what string, code, wantCode int, out, phrase string) {
	t.Helper()
	if code != wantCode || !strings.Contains(out, phrase) {
		t.Fatalf("%s: previous release exited %d, want %d saying %q:\n%s", what, code, wantCode, phrase, out)
	}
}

func TestPreviousReleaseReadsTheStateThisBuildWrites(t *testing.T) {
	binary := requireRollbackRelease(t)
	t.Run("lanes record", func(t *testing.T) { rollbackLanesRecord(t, binary) })
	t.Run("accounts catalog", func(t *testing.T) { rollbackAccountsCatalog(t, binary) })
	t.Run("skipped stall nudges", func(t *testing.T) { rollbackSkippedNudges(t, binary) })
	t.Run("count of open pull requests", func(t *testing.T) { rollbackPRBacklogCount(t, binary) })
	t.Run("a BB thread's request", func(t *testing.T) { rollbackThreadRequest(t, binary) })
	t.Run("the Sessionpipe reader's record", func(t *testing.T) { rollbackSessionpipeRecord(t, binary) })
}

func rollbackSessionpipeRecord(t *testing.T, binary string) {
	f, release := newRollbackFixture(t, binary)
	events, limits := filepath.Join(f.dir, "events.jsonl"), filepath.Join(f.dir, "limits.jsonl")
	loop := "version: 1\nloop:\n  name: example-observed\n  state_dir: state\n  network: {check: \"off\"}\n  adapter: sessionpipe\n  sessionpipe:\n    session: claude-code:" + observedOwnSession + "\n    events_file: events.jsonl\n"
	write(t, f.cfg, loop+"    limits_file: limits.jsonl\n", 0o600)
	write(t, limits, "", 0o600)
	start := time.Now().Add(-time.Minute)
	told := observedEvent("session.started", 1, start, map[string]any{"source": "startup"}) +
		observedEvent("turn.started", 2, start.Add(time.Second), nil) +
		observedEvent("turn.ended", 3, start.Add(2*time.Second), map[string]any{"reason": "error"}) +
		observedEvent("session.ended", 4, start.Add(3*time.Second), map[string]any{"reason": "other"})
	write(t, events, told, 0o600)
	mustRunHere(t, "enable", "-c", f.cfg)
	mustRunHere(t, "tick", "-c", f.cfg)
	record := filepath.Join(f.dir, "state", "targets", "primary", "sessionpipe-read.json")
	if !strings.Contains(string(mustReadFile(t, record)), `"phase":"closed_failed"`) || !strings.Contains(string(mustReadFile(t, record)), `"version":4`) {
		t.Fatalf("this build did not write a schema 4 record of a chat closed after a failed turn: %s", mustReadFile(t, record))
	}
	write(t, f.cfg, loop, 0o600)
	code, out := release.run(t, f, "tick")
	expectRelease(t, "a check of a record with a state it does not know", code, exitOK, out, `"state":"unknown"`)
	expectRelease(t, "a check of a record with a state it does not know", code, exitOK, out, `"action":"none"`)
	write(t, events, told+observedEvent("session.heartbeat", 5, time.Now(), nil), 0o600)
	code, out = release.run(t, f, "tick")
	expectRelease(t, "a check after a heartbeat", code, exitOK, out, `"state":"active"`)
	expectRelease(t, "a check after a heartbeat", code, exitOK, out, `"action":"none"`)
}

func rollbackThreadRequest(t *testing.T, binary string) {
	for _, cmd := range []string{"complete", "await-user"} {
		for _, via := range []string{"bb-plugin", "bb-plugin-tool"} {
			t.Run(cmd+" via "+via, func(t *testing.T) {
				f, release := newRollbackFixture(t, binary)
				stateDir := filepath.Join(f.dir, "state")
				write(t, f.cfg, string(mustReadFile(t, f.cfg))+"  network: {check: \"off\"}\n", 0o600)
				mustRunHere(t, "enable", "-c", f.cfg)
				t.Setenv("BB_THREAD_ID", "thr_primary")
				mustRunHere(t, cmd, "--request", "--via", via, "-c", f.cfg)
				t.Setenv("BB_THREAD_ID", "")
				path := filepath.Join(nativelane.RequestsDir(stateDir), cmd+".request")
				if !strings.Contains(string(mustReadFile(t, path)), `"version":2`) || !strings.Contains(string(mustReadFile(t, path)), `"via":"`+via+`"`) {
					t.Fatal("this build did not write a version 2 request that says how it was asked")
				}
				code, out := release.run(t, f, "tick")
				expectRelease(t, "a check with a version 2 "+cmd+" request", code, exitOK, out, `"action":"wake"`)
				var ctl struct {
					Completed    bool `json:"completed"`
					AwaitingUser bool `json:"awaitingUser"`
				}
				if err := json.Unmarshal(mustReadFile(t, filepath.Join(stateDir, "control.json")), &ctl); err != nil || ctl.Completed || ctl.AwaitingUser {
					t.Fatalf("previous release acted on a version 2 request: %+v %v", ctl, err)
				}
				_, err := os.Stat(path)
				if kept := err == nil; kept != (previousReleaseTag == "v0.5.0") {
					t.Fatalf("previous release kept the request: %t; v0.5.0 does not read it, and a release that knows version 1 refuses and removes it", kept)
				}
			})
		}
	}
}

func rollbackLanesRecord(t *testing.T, binary string) {
	f, release := newRollbackFixture(t, binary)
	fake, repo, project := filepath.Join(f.dir, "fake"), filepath.Join(f.dir, "repo"), filepath.Join(f.dir, "project")
	for _, dir := range []string{fake, project} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(fake, "release"), "", 0o600)
	claude := filepath.Join(f.dir, "bin", "claude-lanes")
	testexec.Script(t, claude, fmt.Sprintf(fakeLaneClaude, fake))
	gitInit(t, repo)
	brief := filepath.Join(f.dir, "brief.md")
	write(t, brief, "Fictional brief: update the example docs page.\n", 0o600)
	f.cfg = filepath.Join(f.dir, "coordinator.yaml")
	write(t, f.cfg, fmt.Sprintf("version: 1\nloop:\n  name: example-coordinator\n  state_dir: coordinator-state\n  prompt: Continue the fictional coordination task.\n  adapter: claude\n  network: {check: \"off\"}\n  claude: {workdir: %s, cli: %s}\n", project, claude), 0o600)
	stateDir := filepath.Join(f.dir, "coordinator-state")
	record := filepath.Join(nativelane.Dir(stateDir), "lanes.json")
	admitted := lanesAdmitted
	t.Cleanup(func() { lanesAdmitted = admitted })
	lanesAdmitted = func() (bool, string) { return true, "admitted" }

	mustRunHere(t, "enable", "-c", f.cfg)
	if err := nativelane.Enable(stateDir, 1, 4, "claude-code"); err != nil {
		t.Fatal(err)
	}
	copied := mustReadFile(t, record)
	code, out := release.run(t, f, "lanes", "list")
	expectRelease(t, "lanes list before a new lane", code, exitOK, out, "0 running, 0 finished")

	mustRunHere(t, "lanes", "spawn", "-c", f.cfg, "--id", "docs", "--route", "primary", "--repo", repo, "--base", "main", "--branch", "lt/docs", "--prompt-file", brief)
	waitUntil(t, "the lane's turn to end", func() bool {
		_, err := os.Stat(filepath.Join(nativelane.TurnDir(stateDir, "docs"), "exit"))
		return err == nil
	})
	newer := mustReadFile(t, record)
	var version struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(newer, &version); err != nil || version.Version != nativelane.VersionWithProvider {
		t.Fatalf("the first new lane wrote the record as version %d, want %d: %v", version.Version, nativelane.VersionWithProvider, err)
	}

	code, out = release.run(t, f, "lanes", "list")
	expectRelease(t, "lanes list after a new lane", code, exitOK, out, "docs\t")
	if !bytes.Equal(mustReadFile(t, record), newer) {
		t.Fatal("previous release's lanes list changed the lanes record")
	}
	code, out = release.run(t, f, "tick")
	expectRelease(t, "a check after a new lane", code, exitOK, out, `"action":"wake","reason":"a lane finished"`)
	waitUntil(t, "the previous release's wake to end", func() bool {
		_, err := os.Stat(filepath.Join(stateDir, "targets", "primary", "exit"))
		return err == nil
	})

	if err := os.WriteFile(record, copied, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out = release.run(t, f, "lanes", "list")
	expectRelease(t, "lanes list with the copy restored", code, exitOK, out, "0 running, 0 finished")
}

func rollbackAccountsCatalog(t *testing.T, binary string) {
	f, release := newRollbackFixture(t, binary)
	dir := filepath.Join(f.dir, "accounts")
	path := filepath.Join(dir, accounts.FileName)
	login := func(name string) string {
		home := filepath.Join(f.dir, name)
		if err := os.Mkdir(home, 0o700); err != nil {
			t.Fatal(err)
		}
		return home
	}
	add := []string{"accounts", "add", "--directory", dir, "--provider", "claude-code", "--selection", "explicit_directory", "--workdir", f.dir}
	mustRunHere(t, append(add, "--label", "Example studio", "--account-dir", login("claude-example"))...)
	copied := mustReadFile(t, path)

	for _, tc := range []struct {
		name   string
		schema int
		lists  string
		raise  func()
	}{
		{"a marked default login", accounts.DefaultLoginSchema, "Example studio", func() {
			if err := accounts.Update(dir, func(c *accounts.File) error { c.Entries[0].DefaultLogin = true; return nil }); err != nil {
				t.Fatal(err)
			}
		}},
		{"a metered account", accounts.BillingSchema, "Example metered", func() {
			mustRunHere(t, append(add, "--label", "Example metered", "--account-dir", login("claude-metered"), "--billing", "metered", "--key-source", "tool_store")...)
		}},
	} {
		code, out := release.runExactly(t, f, "accounts", "list", "--directory", dir)
		expectRelease(t, "accounts list before "+tc.name, code, exitOK, out, "Example studio")
		tc.raise()
		raised := mustReadFile(t, path)
		if got := catalogSchema(dir); got != tc.schema {
			t.Fatalf("%s left the catalog at schema %d, want %d", tc.name, got, tc.schema)
		}
		code, out = release.runExactly(t, f, "accounts", "list", "--directory", dir)
		expectRelease(t, "accounts list after "+tc.name, code, exitOK, out, tc.lists)
		if !bytes.Equal(mustReadFile(t, path), raised) {
			t.Fatalf("previous release's accounts list changed the catalog after %s", tc.name)
		}
		if err := os.WriteFile(path, copied, 0o600); err != nil {
			t.Fatal(err)
		}
		code, out = release.runExactly(t, f, "accounts", "list", "--directory", dir)
		expectRelease(t, "accounts list with the copy restored after "+tc.name, code, exitOK, out, "Example studio")
	}
}

func rollbackSkippedNudges(t *testing.T, binary string) {
	f, release := newRollbackFixture(t, binary)
	dir := filepath.Join(f.dir, "state")
	path := filepath.Join(dir, state.FileName)
	write(t, filepath.Join(f.bbDir, "thr_primary.show"), `{"thread":{"status":"active"}}`, 0o600)
	mustRunHere(t, "enable", "-c", f.cfg)
	code, out := release.run(t, f, "tick")
	expectRelease(t, "a first check", code, exitOK, out, `"state":"active"`)
	copied := mustReadFile(t, path)

	st, err := state.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Nudges, st.QueueDeferrals, st.LastQueueDeferral = 2, 2, time.Now().UTC()
	if err := state.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	mustRunHere(t, "tick", "-c", f.cfg)
	if !bytes.Contains(mustReadFile(t, path), []byte(`"queueDeferrals":2`)) {
		t.Fatal("this build's own check did not keep the skipped nudges")
	}
	code, out = release.run(t, f, "tick")
	expectRelease(t, "a check on state with skipped nudges", code, exitOK, out, `"loop":"example-loop"`)
	for _, field := range []string{`"queueDeferrals":2`, `"lastQueueDeferral":`} {
		if !bytes.Contains(mustReadFile(t, path), []byte(field)) {
			t.Fatalf("previous release dropped %s from state this build wrote", field)
		}
	}

	if err := os.WriteFile(path, copied, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out = release.run(t, f, "status")
	expectRelease(t, "status with the copy restored", code, exitOK, out, "example-loop")
	code, out = release.run(t, f, "tick")
	expectRelease(t, "a check with the copy restored", code, exitOK, out, `"loop":"example-loop"`)
}

func rollbackPRBacklogCount(t *testing.T, binary string) {
	f, release := newRollbackFixture(t, binary)
	write(t, f.cfg, string(mustReadFile(t, f.cfg))+"  network: {check: \"off\"}\n  pr_backlog: {repo: example/project, max_open: 2}\n", 0o600)
	asked := filepath.Join(f.dir, "gh-asked")
	write(t, filepath.Join(f.dir, "bin", "gh"), "#!/bin/sh\n: > '"+asked+"'\nexit 1\n", 0o700)
	mustRunHere(t, "enable", "-c", f.cfg)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	policy := cfg.Loop.PRBacklog.Policy()
	dir := filepath.Join(f.dir, "state")
	path := filepath.Join(dir, state.FileName)
	count := 300
	now := time.Now().UTC()
	saved := prbacklog.Update(nil, policy, prbacklog.Report{CountOnly: &count, Failure: "timeout"}, now)
	if err := state.Save(dir, state.File{PRBacklog: saved}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(mustReadFile(t, path), []byte(`"countOnly":300`)) {
		t.Fatal("this build did not save the count")
	}
	code, out := release.run(t, f, "status")
	expectRelease(t, "status on state with a count", code, exitOK, out, "example-loop")

	write(t, filepath.Join(f.bbDir, "thr_primary.show"), `{"thread":{"status":"idle"}}`, 0o600)
	code, out = release.run(t, f, "tick")
	expectRelease(t, "a check on state with a count", code, exitOK, out, `"loop":"example-loop"`)
	if _, err := os.Stat(asked); err != nil {
		t.Fatalf("previous release used the saved count instead of asking again: %v\n%s", err, out)
	}
	st, err := state.Load(dir)
	if err != nil || st.PRBacklog == nil {
		t.Fatalf("this build cannot read the state the previous release wrote: %+v %v", st.PRBacklog, err)
	}
	if c := st.PRBacklog; c.Version != 1 || c.CountOnly != nil || !c.Valid(policy, time.Now()) || c.Status(policy, time.Now()) != "unknown" {
		t.Fatalf("previous release left %+v", c)
	}
}
