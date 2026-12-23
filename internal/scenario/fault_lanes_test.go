package scenario

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/nativelane"
)

const (
	laneRoute     = "codex-lane-route"
	laneBrief     = "Fictional lane brief"
	lanesFile     = nativelane.RecordFile
	beforeSaving  = "lane-worktree"
	afterSaving   = "lane-recorded"
	afterTheStart = "started"
)

var recordDamage = map[string]func([]byte) []byte{
	"empty":     func([]byte) []byte { return nil },
	"truncated": func(b []byte) []byte { return b[:len(b)/2] },
	"garbage":   func([]byte) []byte { return []byte("\x00\x01not a record{") },
}

func laneLoop(t *testing.T, maxActive int) *World {
	t.Helper()
	w := NewWorld(t, scenarioStart)
	w.Init("await_user", "error")
	workdir, _ := json.Marshal(w.Project)
	w.Fallbacks(fallbacksFile(`  - id: `+laneRoute+`
    adapter: codex
    provider: codex
    group: codex-account-a
    codex: {workdir: `+strings.ReplaceAll(string(workdir), "%", "%%")+`, cli: "%[1]s/codex", model: example-lane-model, sandbox: workspace-write}
`), func(l map[string]any) {
		l["limits"] = map[string]any{"no_progress_timeout": "240h"}
	})
	w.installGitProxy(t)
	w.otherLoops = true
	if err := nativelane.Enable(w.runtimeDir(), maxActive, 10, "codex"); err != nil {
		t.Fatal(err)
	}
	w.Control("enable")
	w.Advance(time.Minute)
	w.setupWake(primaryThread)
	return w
}

func (w *World) lanesPath() string {
	return filepath.Join(w.runtimeDir(), filepath.FromSlash(lanesFile))
}

func (w *World) requestPath(id string) string {
	return filepath.Join(nativelane.RequestsDir(w.runtimeDir()), id+".json")
}

func (w *World) requestLane(id string) []byte {
	w.t.Helper()
	b, err := json.Marshal(nativelane.SpawnRequest{Version: nativelane.RequestVersion, ID: id, Loop: "example-loop", Route: laneRoute,
		Repo: w.Project, Base: "HEAD", Branch: "lane/" + id, RequestedAt: w.Now, Prompt: laneBrief + " " + id + "."})
	if err != nil {
		w.t.Fatal(err)
	}
	if err := nativelane.EnsureRequestsDir(w.runtimeDir()); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(w.requestPath(id), b, 0o600); err != nil {
		w.t.Fatal(err)
	}
	return b
}

func (w *World) laneTurns(id string) int {
	w.t.Helper()
	var sends []Send
	readLines(w.t, filepath.Join(w.world, "sends.jsonl"), &sends)
	n := 0
	for _, m := range sends {
		if m.Kind == "turn" && strings.Contains(m.Message, laneBrief+" "+id+".") {
			n++
		}
	}
	return n
}

func (w *World) laneState(id string) string {
	w.t.Helper()
	f, _, err := nativelane.Load(w.runtimeDir())
	if err != nil {
		w.t.Fatal(err)
	}
	l, ok := f.Find(id)
	if !ok {
		return "not recorded"
	}
	return l.State
}

func (w *World) waitFor(what string, done func() bool) {
	w.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			w.t.Fatalf("SETUP FAILURE: %s did not happen in %s", what, w.Name)
		}
	}
}

func (w *World) laneTurnEnds(id string) {
	w.t.Helper()
	w.waitFor("the end of lane "+id+"'s turn", func() bool {
		st, err := runner.Dir(nativelane.TurnDir(w.runtimeDir(), id)).Status()
		return err == nil && st.Phase == runner.Finished
	})
}

func (w *World) standinsEnd() {
	w.t.Helper()
	w.waitFor("the end of every stand-in", func() bool {
		started, serr := os.Stat(filepath.Join(w.world, "standin.started"))
		ended, eerr := os.Stat(filepath.Join(w.world, "standin.ended"))
		return serr == nil && eerr == nil && started.Size() == ended.Size()
	})
}

func (w *World) killLaneStart(id, point string) *Step {
	w.t.Helper()
	held := point
	if point == afterTheStart {
		held = afterSaving
	}
	if err := os.WriteFile(filepath.Join(w.world, "hold."+held), nil, 0o600); err != nil {
		w.t.Fatal(err)
	}
	cmd := exec.Command(keepgoingBin, "tick", "-c", w.Config, "--now", w.stamp())
	cmd.Dir = w.Root
	cmd.Env = append(append([]string{}, w.env...), "BB_THREAD_ID=")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Start(); err != nil {
		w.t.Fatal(err)
	}
	ended := false
	end := func() {
		if !ended {
			ended = true
			cmd.Process.Kill()
			cmd.Wait()
		}
	}
	defer end()
	w.waitFor("the lane start reaching "+held, func() bool { return fileExists(filepath.Join(w.world, held+".held")) })
	release := func() {
		if err := os.WriteFile(filepath.Join(w.world, held+".release"), nil, 0o600); err != nil {
			w.t.Fatal(err)
		}
	}
	if point == afterTheStart {
		saving, err := lock.AcquireNamed(nativelane.Dir(w.runtimeDir()), "lanes")
		if err != nil {
			w.t.Fatalf("SETUP FAILURE: the lanes record could not be locked: %v", err)
		}
		defer saving.Release()
		release()
		w.waitFor("the lane's turn", func() bool { return w.laneTurns(id) > 0 })
		end()
		w.laneTurnEnds(id)
	} else {
		end()
		release()
	}
	w.standinsEnd()
	s := w.record("killed at "+point, Result{Code: cmd.ProcessState.ExitCode(), Stdout: out.String(), Stderr: errb.String()}, nil)
	if s.Result.Code == 0 || out.Len() > 0 {
		w.Failf(s, "the check was not killed: exit %d\n%s", s.Result.Code, out.String())
	}
	return s
}

func TestFaultKilledLaneStart(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, point, state string
		turns, maxActive   int
		refused            string
	}{
		{"after the turn starts, before its outcome is saved", afterTheStart, nativelane.Unknown, 1, 1, ""},
		{"after the lane is recorded, before its turn starts", afterSaving, nativelane.Unknown, 0, 2, `lane "docs" already exists`},
		{"before the lane is recorded", beforeSaving, "not recorded", 0, 2, "lane directory"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := laneLoop(t, c.maxActive)
			w.requestLane("docs")
			w.Advance(time.Minute)
			s := w.killLaneStart("docs", c.point)
			w.Check(s, "the kill landed where it was placed", check(w.laneState("docs") == c.state && w.laneTurns("docs") == c.turns,
				"lane %s after %d turns, want %s after %d", w.laneState("docs"), w.laneTurns("docs"), c.state, c.turns))

			for i := 1; i <= 3; i++ {
				w.Advance(10 * time.Minute)
				s = w.Tick()
				w.Check(s, fmt.Sprintf("restart %d never starts the lane again", i), all(exit(s, 0), holds(s),
					check(w.laneTurns("docs") == c.turns, "%d turns, want %d", w.laneTurns("docs"), c.turns),
					check(w.laneState("docs") == c.state, "lane %s, want %s", w.laneState("docs"), c.state),
					check(!fileExists(w.requestPath("docs")), "the request is still pending"),
				))
				if i == 1 && c.refused != "" {
					w.Check(s, "the leftover request is refused with its reason", check(strings.Contains(s.Result.Stdout, "lane request docs refused, nothing started") &&
						strings.Contains(warningsOf(s), c.refused), "warnings %s", warningsOf(s)))
				}
			}
			if c.state != nativelane.Unknown {
				return
			}
			list := w.Run("lanes", "list", "-c", w.Config)
			w.Check(s, "lanes list shows the unknown lane", check(list.Code == 0 && strings.Contains(list.Stdout, "1 unknown") && strings.Contains(list.Stdout, "docs\tunknown"), "exit %d %s%s", list.Code, list.Stdout, list.Stderr))
			if c.maxActive != 1 {
				return
			}
			w.requestLane("notes")
			w.Advance(time.Minute)
			s = w.Tick()
			w.Check(s, "the unknown lane keeps its slot", all(exit(s, 0),
				check(strings.Contains(warningsOf(s), "1 lane(s) running or unknown, max-active 1"), "warnings %s", warningsOf(s)),
				check(w.laneTurns("notes") == 0 && w.laneState("notes") == "not recorded", "notes is %s after %d turns", w.laneState("notes"), w.laneTurns("notes")),
			))
		})
	}
}

func warningsOf(s *Step) string { return fmt.Sprint(s.Tick["warnings"]) }

func TestFaultDamagedLanesRecord(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"empty", "truncated", "garbage"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			w := laneLoop(t, 2)
			w.requestLane("docs")
			w.Advance(time.Minute)
			w.killLaneStart("docs", afterTheStart)
			request := w.requestLane("notes")
			w.Thread(primaryThread).FinishTurn()

			good, err := os.ReadFile(w.lanesPath())
			if err != nil {
				t.Fatal(err)
			}
			damaged := recordDamage[how](good)
			if err := os.WriteFile(w.lanesPath(), damaged, 0o600); err != nil {
				t.Fatal(err)
			}
			untouched := func(s *Step, after string) {
				t.Helper()
				now, err := os.ReadFile(w.lanesPath())
				w.Check(s, "the damaged record is unchanged after "+after, check(err == nil && bytes.Equal(now, damaged), "%s was rewritten: %v", lanesFile, err))
				waiting, err := os.ReadFile(w.requestPath("notes"))
				w.Check(s, "the request waits unchanged after "+after, check(err == nil && bytes.Equal(waiting, request), "request: %v", err))
				w.Check(s, "no lane starts after "+after, check(w.laneTurns("docs") == 1 && w.laneTurns("notes") == 0 && !fileExists(nativelane.LaneDir(w.runtimeDir(), "notes")),
					"docs ran %d turns, notes %d", w.laneTurns("docs"), w.laneTurns("notes")))
			}

			w.Advance(time.Hour)
			s := w.Tick()
			w.Check(s, "a check sends nothing and names the record", all(exit(s, 0), action(s, "none"), nothingSent(s), holds(s),
				check(strings.Contains(warningsOf(s), lanesFile), "warnings %s", warningsOf(s))))
			untouched(s, "a check")

			st := w.Run("status", "-c", w.Config)
			w.Check(s, "status works and names the record", check(st.Code == 0 && strings.Contains(st.Stdout, lanesFile), "status: exit %d\n%s%s", st.Code, st.Stdout, st.Stderr))
			list := w.Run("lanes", "list", "-c", w.Config)
			w.Check(s, "lanes list fails and names the record", check(list.Code == 1 && strings.Contains(list.Stderr, lanesFile), "lanes list: exit %d %s", list.Code, list.Stderr))
			off := w.Run("lanes", "disable", "-c", w.Config)
			w.Check(s, "lanes disable fails and names the record", check(off.Code == 1 && strings.Contains(off.Stderr, lanesFile), "lanes disable: exit %d %s", off.Code, off.Stderr))
			untouched(s, "status and lanes commands")

			s = w.Control("pause")
			w.Check(s, "pause works", all(exit(s, 0), holds(s, "paused")))
			w.Advance(time.Hour)
			s = w.Tick()
			w.Check(s, "a held check keeps the pause and sends nothing", all(exit(s, 0), holds(s, "paused"), nothingSent(s)))
			untouched(s, "a pause and a held check")

			if err := os.WriteFile(w.lanesPath(), good, 0o600); err != nil {
				t.Fatal(err)
			}
			w.Control("resume")
			w.Advance(time.Minute)
			s = w.Tick()
			w.laneTurnEnds("notes")
			w.standinsEnd()
			w.Check(s, "the restored record still holds the unknown lane, and the waiting request starts once", check(
				w.laneState("docs") == nativelane.Unknown && w.laneTurns("docs") == 1 && w.laneTurns("notes") == 1,
				"docs is %s after %d turns, notes ran %d", w.laneState("docs"), w.laneTurns("docs"), w.laneTurns("notes")))
		})
	}
}

func TestFaultDamagedLaneRequest(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"empty", "truncated", "garbage"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			w := laneLoop(t, 2)
			damaged := recordDamage[how](w.requestLane("docs"))
			if err := os.WriteFile(w.requestPath("docs"), damaged, 0o600); err != nil {
				t.Fatal(err)
			}
			s := w.Control("pause")
			w.Check(s, "pause works", all(exit(s, 0), holds(s, "paused")))
			w.Advance(time.Hour)
			s = w.Tick()
			now, err := os.ReadFile(w.requestPath("docs"))
			w.Check(s, "a held check leaves the damaged request alone", all(exit(s, 0), holds(s, "paused"), nothingSent(s),
				check(err == nil && bytes.Equal(now, damaged), "the request changed: %v", err)))
			list := w.Run("lanes", "list", "-c", w.Config)
			w.Check(s, "lanes list names the damaged request", check(list.Code == 0 && strings.Contains(list.Stdout, "docs.json\tunreadable request"), "lanes list: exit %d %s%s", list.Code, list.Stdout, list.Stderr))
			st := w.Run("status", "-c", w.Config)
			w.Check(s, "status works and counts it", check(st.Code == 0 && strings.Contains(st.Stdout, "1 requested"), "status: exit %d\n%s%s", st.Code, st.Stdout, st.Stderr))

			w.Control("resume")
			for i := 1; i <= 2; i++ {
				w.Advance(time.Minute)
				s = w.Tick()
				w.Check(s, fmt.Sprintf("check %d starts nothing", i), all(exit(s, 0), holds(s),
					check(w.laneTurns("docs") == 0 && w.laneState("docs") == "not recorded", "docs is %s after %d turns", w.laneState("docs"), w.laneTurns("docs"))))
				if i == 1 {
					w.Check(s, "the check names the refused request", check(strings.Contains(warningsOf(s), "lane request docs refused, nothing started"), "warnings %s", warningsOf(s)))
				}
			}
			_, err = os.Lstat(w.requestPath("docs"))
			list = w.Run("lanes", "list", "-c", w.Config)
			w.Check(s, "the refusal is kept in place of the request", check(errors.Is(err, os.ErrNotExist) && strings.Contains(list.Stdout, "docs\trefused\tthe request file was refused"), "%v\n%s", err, list.Stdout))
		})
	}
}
