package scenario

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/testkill"
)

func (w *World) runtimeDir() string { return filepath.Join(filepath.Dir(w.Config), "state") }

func (w *World) killAfter(command string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.world, "kill."+command), nil, 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *World) killBefore(command string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.world, "killbefore."+command), nil, 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func failingTurns(th *Thread) {
	fail := func(th *Thread) {
		th.Event("provider/error", map[string]any{"willRetry": false, "errorInfo": map[string]any{"category": "unknown", "httpStatusCode": nil, "providerCode": "unknown"}})
		th.Set("error")
	}
	th.OnSend = func(th *Thread, m Send) { th.StartTurn(); fail(th) }
	fail(th)
}

func (w *World) killedTick(label string) *Step {
	w.t.Helper()
	r := w.Run("tick", "-c", w.Config, "--now", w.stamp())
	s := w.record(label, r, nil)
	if r.Code != testkill.Code {
		w.Failf(s, "the check was not killed: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	return s
}

func reprompts(s *Step) int {
	var st struct {
		State struct {
			Reprompts int `json:"reprompts"`
		} `json:"state"`
	}
	json.Unmarshal([]byte(s.Status.Raw), &st)
	return st.State.Reprompts
}

func TestFaultKilledCheck(t *testing.T) {
	t.Parallel()

	t.Run("while observing, before anything is written", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		w.Init("await_user")
		w.Control("enable")
		failingTurns(w.Thread(primaryThread))
		w.killAfter("show")
		w.Advance(time.Minute)
		s := w.killedTick("killed while observing")
		w.Check(s, "nothing was sent", nothingSent(s))
		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "the restart does the check that was interrupted", all(
			action(s, "reprompt"), sentExactly(s, Send{Kind: "retry", Thread: primaryThread}), holds(s),
			check(reprompts(s) == 1, "%d re-prompts counted, want 1", reprompts(s)),
		))
	})

	t.Run("after a turn retry, before the check is saved", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		w.Init("await_user")
		w.Control("enable")
		failingTurns(w.Thread(primaryThread))
		w.killAfter("retry")
		w.Advance(time.Minute)
		s := w.killedTick("killed after the retry")
		w.Check(s, "the retry was sent", sentExactly(s, Send{Kind: "retry", Thread: primaryThread}))
		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "no hold is lost or invented", holds(s))
		w.Check(s, "the restart does not retry again inside the backoff", all(action(s, "none"), nothingSent(s)))
		w.Check(s, "the interrupted retry is counted", check(reprompts(s) >= 1 && len(s.Sent) == 0, "after the restart %d re-prompts are counted and it sent %s", reprompts(s), describeSends(s.Sent)))
	})

	t.Run("after a stop, before the check is saved", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		w.Init("await_user", "stop")
		w.Control("enable")
		th := w.Thread(primaryThread)
		w.Advance(time.Minute)
		w.Tick()
		w.Control("stop")
		w.killAfter("stop")
		w.Advance(time.Minute)
		s := w.killedTick("killed after the stop")
		w.Check(s, "the stop was sent", check(bbCommands(s, "stop") == 1, "bb thread stop ran %d times", bbCommands(s, "stop")))
		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "the stop hold is kept", holds(s, "stop"))
		w.Check(s, "the stop is sent again at most once", check(bbCommands(s, "stop") <= 1, "the restart sent the stop %d times", bbCommands(s, "stop")))
		_ = th
	})

	t.Run("before a stop is made", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		w.Init("await_user", "stop")
		w.Control("enable")
		w.Advance(time.Minute)
		w.Tick()
		w.Control("stop")
		w.killBefore("stop")
		w.Advance(time.Minute)
		s := w.killedTick("killed before the stop")
		w.Check(s, "the stop was recorded and not made", check(bbCommands(s, "stop") == 0, "bb thread stop ran %d times", bbCommands(s, "stop")))
		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "the restart makes the stop", all(holds(s, "stop"), check(bbCommands(s, "stop") == 1, "bb thread stop ran %d times", bbCommands(s, "stop"))))
	})

	t.Run("after a handoff brief, before the check is saved", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		limitLoop(w, existingFallback)
		primary := w.Thread(primaryThread)
		w.Control("enable")
		w.Advance(time.Minute)
		w.setupWake(primaryThread)
		w.Advance(20 * time.Minute)
		primary.RateLimited(w.Now.Add(5 * time.Hour))
		w.killAfter("tell")
		w.Advance(time.Minute)
		s := w.killedTick("killed after the handoff brief")
		w.Check(s, "the brief was sent", sentExactly(s, Send{Kind: "tell", Thread: altThread, Mode: "auto"}))
		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "the restart holds for a person and sends nothing", all(
			action(s, "await_user"), holds(s, "awaitingUser"), nothingSent(s),
			reasonHas(s, "a handoff brief to "+altCandidate+" may have been delivered. Check that conversation"),
		))
		w.Advance(10 * time.Minute)
		s = w.Tick()
		w.Check(s, "held checks send nothing", all(holds(s, "awaitingUser"), nothingSent(s)))
	})

	t.Run("after a switch-back brief, before the check is saved", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		limitLoop(w, existingFallback)
		primary, alt := w.Thread(primaryThread), w.Thread(altThread)
		w.Control("enable")
		w.Advance(time.Minute)
		w.setupWake(primaryThread)
		w.Advance(20 * time.Minute)
		reset := w.Now.Add(5 * time.Hour)
		primary.RateLimited(reset)
		w.Advance(time.Minute)
		s := w.Tick()
		w.Check(s, "handoff", all(action(s, "handoff"), targetIs(s, altCandidate, altThread)))
		w.At(reset.Add(10 * time.Minute))
		w.Commit("feat: fictional work on the fallback")
		alt.FinishTurn()
		primary.FinishTurn()
		w.killAfter("tell")
		w.Advance(time.Minute)
		s = w.killedTick("killed after the switch-back brief")
		w.Check(s, "the switch-back brief was sent", sentExactly(s, Send{Kind: "tell", Thread: primaryThread, Mode: "auto"}))
		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "the restart holds for a person and sends nothing", all(
			action(s, "await_user"), holds(s, "awaitingUser"), nothingSent(s),
			reasonHas(s, "a switch-back brief to primary may have been delivered. Check that conversation"),
		))
	})

	t.Run("with a send allowance, after the send", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		w.Init("await_user")
		w.EditConfig(func(l map[string]any) { l["limits"] = map[string]any{"max_sends": 9} })
		w.Control("enable")
		failingTurns(w.Thread(primaryThread))
		w.killAfter("retry")
		w.Advance(time.Minute)
		w.killedTick("killed after the retry")
		used := func() int {
			var v struct {
				Used int `json:"used"`
			}
			b, _ := os.ReadFile(filepath.Join(w.runtimeDir(), "sends.json"))
			json.Unmarshal(b, &v)
			return v.Used
		}
		s := w.record("after the kill", Result{}, nil)
		w.Check(s, "the interrupted send was counted against the allowance before it was made", check(used() == 1, "allowance used %d, want 1", used()))
	})

	killDuringReport := func(w *World, typ, label string) *Step {
		cmd := exec.Command(keepgoingBin, "tick", "-c", w.Config, "--now", w.stamp())
		cmd.Dir = w.Root
		cmd.Env = append(append([]string{}, w.env...), "BB_THREAD_ID=")
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		var pid atomic.Int64
		w.Hooks.OnReport(func(got string) {
			if got != typ {
				return
			}
			if p, err := os.FindProcess(int(pid.Load())); err == nil && pid.Load() > 0 {
				testkill.Process(p)
			}
		})
		if err := cmd.Start(); err != nil {
			w.t.Fatal(err)
		}
		pid.Store(int64(cmd.Process.Pid))
		cmd.Wait()
		w.Hooks.OnReport(nil)
		s := w.record(label, Result{Code: cmd.ProcessState.ExitCode(), Stdout: out.String(), Stderr: errb.String()}, nil)
		if s.Result.Code != testkill.Code {
			w.Failf(s, "the check was not killed: exit %d", s.Result.Code)
		}
		return s
	}

	t.Run("while the report of a hold is being delivered", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		w.Init("await_user")
		w.EditConfig(func(l map[string]any) {
			errs, _ := l["errors"].(map[string]any)
			errs["max_reprompts"] = 1
		})
		w.Control("enable")
		failingTurns(w.Thread(primaryThread))
		w.Advance(time.Minute)
		s := w.Tick()
		w.Check(s, "the one re-prompt allowed", all(action(s, "reprompt"), sentExactly(s, Send{Kind: "retry", Thread: primaryThread})))
		w.Advance(11 * time.Minute)
		s = killDuringReport(w, "keepgoing.await_user", "killed while reporting the hold")
		w.Check(s, "the hold was saved before its report", all(holds(s, "awaitingUser"), nothingSent(s), reported(s, "keepgoing.await_user")))
		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "the restart keeps the hold and sends nothing", all(holds(s, "awaitingUser"), action(s, "none"), nothingSent(s), noCalls(s)))
		w.Check(s, "the report is not sent again", noReports(s))
	})

	t.Run("while a report without a hold is being delivered", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		w.Init("await_user")
		w.Control("enable")
		w.writeJSON(primaryThread+".interactions", []map[string]any{{"id": "pint_example1", "status": "pending"}})
		w.Advance(time.Minute)
		s := killDuringReport(w, "keepgoing.await_user", "killed while reporting the question")
		w.Check(s, "nothing was sent", all(nothingSent(s), reported(s, "keepgoing.await_user")))
		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "the restart sends nothing", all(action(s, "none"), nothingSent(s)))
		w.Check(s, "the report is not sent again", noReports(s))
	})
}

func bbCommands(s *Step, command string) int {
	n := 0
	for _, c := range s.Calls {
		if len(c) > 1 && c[1] == command {
			n++
		}
	}
	return n
}

func TestFaultStopDamagedControl(t *testing.T) {
	t.Parallel()
	for name, damaged := range map[string]string{
		"empty":     "",
		"truncated": `{"enabled":true,"paused":`,
		"garbage Z": "Z-fictional-control",
		"garbage Q": "Q-fictional-control",
		"timestamp": `{"enabled":true,"updatedAt":"fictional-time-sentinel"}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := NewWorld(t, scenarioStart)
			w.Init("stop")
			w.Control("enable")
			w.Advance(time.Minute)
			w.setupWake(primaryThread)

			w.Thread(primaryThread).FinishTurn()

			path := filepath.Join(w.runtimeDir(), "control.json")
			healthy, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
				t.Fatal(err)
			}
			calls := filepath.Join(w.world, "calls.jsonl")
			sends := filepath.Join(w.runtimeDir(), "sends.json")
			beforeCalls, beforeSends := readFile(w, calls), readFile(w, sends)
			r := w.Run("stop", "-c", w.Config)
			if r.Code != 0 || r.Stdout != "example-loop: stop saved\n" || !strings.HasPrefix(r.Stderr, "control.json: invalid control record\nthe stop could not be saved in the loop's own controls, so it is saved outside them") || strings.Contains(r.Stderr, "fictional") {
				t.Errorf("expected the fixed control refusal and a stop saved outside, got exit %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
			}
			if readFile(w, path) != damaged {
				t.Error("stop changed the damaged control record")
			}
			if readFile(w, calls) != beforeCalls {
				t.Error("stop called BB")
			}
			if w.sendsSince() != 0 || readFile(w, sends) != beforeSends {
				t.Error("stop sent work or changed the send record")
			}
			var probes [][]string
			readLines(t, filepath.Join(w.world, "probes.jsonl"), &probes)
			if len(probes) != w.probesSeen || w.Net.take() != 0 || len(w.Hooks.Events()) != w.hooksSeen {
				t.Error("stop probed a provider, checked connectivity or sent a report")
			}
			w.checkHoldOutsideControls(&Step{Label: "stop with control.json " + name, At: w.Now, Result: r}, "stop", r, path, healthy, []byte(damaged))
		})
	}
}

func TestFaultDamagedRecord(t *testing.T) {
	t.Parallel()
	type expect struct {
		file                    string
		mayAct                  bool
		tickExit                int
		named                   string
		statusWorks, pauseWorks bool
	}
	freezes := runtime.GOOS == "darwin" || runtime.GOOS == "linux"
	cases := []expect{
		{file: "control.json", tickExit: 1, named: "control.json", pauseWorks: true},
		{file: "state.json", tickExit: 1, named: "state.json", pauseWorks: true},
		{file: "sends.json", tickExit: 0, named: "sends.json", statusWorks: true, pauseWorks: true},
		{file: "progress.json", tickExit: 0, named: "progress.json", statusWorks: true, pauseWorks: true},
		{file: "health.json", tickExit: 0, named: "health.json", statusWorks: true, pauseWorks: true},
		{file: "incidents.json", mayAct: true, tickExit: 1, named: "incident history", statusWorks: true},
		{file: "deliveries.json", mayAct: true, tickExit: 0, statusWorks: true, pauseWorks: true},
		{file: "graph.json", mayAct: true, tickExit: 0, statusWorks: true, pauseWorks: true},
	}
	for _, c := range cases {
		for _, how := range []string{"empty", "truncated", "garbage"} {
			t.Run(c.file+"/"+how, func(t *testing.T) {
				t.Parallel()
				w := NewWorld(t, scenarioStart)
				w.Init("await_user", "error")
				w.Thread(altThread)
				w.Fallbacks(fallbacksFile(existingFallback), nil)
				w.EditConfig(func(l map[string]any) {
					l["limits"] = map[string]any{"max_sends": 9, "no_progress_timeout": "24h"}
				})
				primary := w.Thread(primaryThread)
				w.Control("enable")
				w.Advance(time.Minute)
				w.setupWake(primaryThread)
				w.Control("await-user", "--note", "fictional question")
				w.Control("resume")
				primary.FinishTurn()
				primary.OnSend = nil
				path := filepath.Join(w.runtimeDir(), c.file)
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("%s was not written by the setup: %v", c.file, err)
				}
				damaged := recordDamage[how](b)
				if err := os.WriteFile(path, damaged, 0o600); err != nil {
					t.Fatal(err)
				}

				w.Advance(time.Hour)
				r := w.Run("tick", "-c", w.Config, "--now", w.stamp())
				s := &Step{Label: "check with " + c.file + " " + how, At: w.Now, Result: r}
				sent := w.sendsSince()
				if c.mayAct {
					w.Check(s, "a damaged diagnostic record does not stop the work", check(sent == 1, "%d sends, want the idle wake", sent))
				} else {
					w.Check(s, "a damaged record that decides fails closed", check(sent == 0, "%d sends", sent))
				}
				w.Check(s, "the check's exit code", exit(s, c.tickExit))
				if c.named != "" {
					w.Check(s, "the check names the damaged record", check(strings.Contains(r.Stderr, c.named), "stderr %q", r.Stderr))
				}
				now, _ := os.ReadFile(path)
				w.Check(s, "the damaged record is not rewritten", check(bytes.Equal(now, damaged), "%s was rewritten", c.file))

				st := w.Run("status", "-c", w.Config)
				if c.statusWorks {
					w.Check(s, "status works", check(st.Code == 0, "status: exit %d %s", st.Code, st.Stderr))
				} else {
					w.Check(s, statusNamesIt, statusExplains(st, c.file))
				}
				p := w.Run("pause", "-c", w.Config)
				if c.pauseWorks {
					w.Check(s, "pause works", check(p.Code == 0, "pause: exit %d %s", p.Code, p.Stderr))
					if c.file == "control.json" && !freezes {
						w.checkHoldOutsideControls(s, "pause", p, path, b, damaged)
					} else if c.file == "control.json" {
						frozen, _ := os.ReadFile(path)
						var records []struct {
							Raw       []byte `json:"raw"`
							Authority string `json:"authority"`
						}
						decodeErr := json.Unmarshal(frozen, &records)
						preserved := decodeErr == nil && len(records) == 1 && bytes.Equal(records[0].Raw, damaged) && records[0].Authority == "unknown"
						w.Check(s, "freeze retains exact damaged evidence with unknown authority", check(preserved, "evidence not preserved"))
						for _, args := range [][]string{{"status", "-c", w.Config}, {"doctor", "--offline", "-c", w.Config}} {
							diagnostic := w.Run(args...)
							text := diagnostic.Stdout + diagnostic.Stderr
							w.Check(s, "frozen diagnostics retain unavailable authority without backup recovery", check(diagnostic.Code != 0 && strings.Contains(text, "No supported repair, release or resume exists") && !strings.Contains(text, "restore control.json from a copy"), "unsafe diagnostic: %s", text))
						}
						again := w.Run("pause", "-c", w.Config)
						after, _ := os.ReadFile(path)
						w.Check(s, "repeat freeze preserves incident", check(again.Code == 0 && bytes.Equal(after, frozen), "repeat freeze changed or failed"))
					}
				} else if c.file == "incidents.json" {
					w.Check(s, "pause is saved, with a warning", check(p.Code == 1 && strings.Contains(p.Stderr, "warning: control saved"), "pause: exit %d %s", p.Code, p.Stderr))
				}
			})
		}
	}
}

const statusNamesIt = "status names the damaged record, says what to do, and still prints what it can"

func (w *World) checkHoldOutsideControls(s *Step, command string, saved Result, path string, healthy, damaged []byte) {
	w.t.Helper()
	outside := "the " + command + " could not be saved in the loop's own controls, so it is saved outside them"
	w.Check(s, "the "+command+" says once that it is saved, and where", all(
		check(saved.Code == 0 && saved.Stdout == "example-loop: "+command+" saved\n", "exit %d, stdout %q", saved.Code, saved.Stdout),
		check(strings.HasPrefix(saved.Stderr, "control.json") && strings.Count(saved.Stderr, "\n") == 2 && strings.Count(saved.Stderr, outside) == 1, "stderr %q", saved.Stderr),
		check(!strings.Contains(saved.Stderr, "not acknowledged") && !strings.Contains(saved.Stderr, "not saved"), "stderr contradicts itself: %q", saved.Stderr)))
	unchanged := func() error {
		now, err := os.ReadFile(path)
		return check(err == nil && bytes.Equal(now, damaged), "control.json changed or could not be read: %v", err)
	}
	w.Check(s, "the "+command+" leaves the damaged control record", unchanged())
	sent := w.sendsSince()
	tick := func(name string, code int) Result {
		w.Advance(time.Hour)
		r := w.Run("tick", "-c", w.Config, "--now", w.stamp())
		w.Check(s, name, all(check(r.Code == code, "exit %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr), check(w.sendsSince() == sent, "%d sends, want %d", w.sendsSince(), sent)))
		return r
	}
	held := tick("a check with the damaged record starts nothing", 1)
	w.Check(s, "that check names the "+command, check(strings.Contains(held.Stderr, "the saved "+command+" could not be moved into the loop's controls, so nothing starts"), "stderr %q", held.Stderr))
	w.Check(s, "that check leaves the damaged control record", unchanged())
	if err := os.WriteFile(path, healthy, 0o600); err != nil {
		w.t.Fatal(err)
	}
	holds := func() (paused, stopped bool) {
		var ctl struct{ Paused, Stop bool }
		if b, err := os.ReadFile(path); err != nil || json.Unmarshal(b, &ctl) != nil {
			w.Failf(s, "the controls cannot be read: %v", err)
		}
		return ctl.Paused, ctl.Stop
	}
	if paused, stopped := holds(); paused || stopped {
		w.Failf(s, "the healthy record already holds the loop: paused %v, stopped %v", paused, stopped)
	}
	for _, name := range []string{"the first check with a healthy record holds the loop", "the check after it still holds the loop"} {
		tick(name, 0)
		paused, stopped := holds()
		w.Check(s, name+" from its own controls", check(paused == (command == "pause") && stopped == (command == "stop"), "paused %v, stopped %v", paused, stopped))
	}
}

func statusExplains(r Result, file string) error {
	text := r.Stdout + r.Stderr
	return all(
		check(r.Code == 1, "status exits %d", r.Code),
		check(strings.Contains(text, file) && strings.Contains(strings.ToLower(text), "restore"), "it does not name %s with what to do: %q", file, strings.TrimSpace(text)),
		check(strings.Contains(r.Stdout, "example-loop"), "it prints nothing else"),
	)
}

func (w *World) sendsSince() int {
	var sends []Send
	readLines(w.t, filepath.Join(w.world, "sends.jsonl"), &sends)
	return len(sends) - w.sendsSeen
}

const secondFallback = `  - id: claude-third-account
    adapter: bb
    provider: claude-code
    group: claude-account-d
    bb: {thread: thr_example_third, cli: "%[1]s/bb", model: example-third-model, reasoning: medium}
    probe: {model: example-probe-model, cli: "%[1]s/claude"}
`

func TestFaultHandoffBriefKilledThenResumed(t *testing.T) {
	t.Parallel()
	for _, follow := range []bool{false, true} {
		name := "resumed as is"
		if follow {
			name = "retargeted to the briefed fallback, then resumed"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := NewWorld(t, scenarioStart)
			w.Thread("thr_example_third")
			limitLoop(w, existingFallback, secondFallback)
			primary := w.Thread(primaryThread)
			w.Control("enable")
			w.Advance(time.Minute)
			w.setupWake(primaryThread)
			w.Advance(20 * time.Minute)
			primary.RateLimited(w.Now.Add(5 * time.Hour))
			w.killAfter("tell")
			w.Advance(time.Minute)
			s := w.killedTick("killed after the handoff brief")
			w.Check(s, "the brief went to the first fallback", sentExactly(s, Send{Kind: "tell", Thread: altThread, Mode: "auto"}))
			w.Advance(time.Minute)
			s = w.Tick()
			w.Check(s, "the restart holds and sends nothing", all(action(s, "await_user"), holds(s, "awaitingUser"), nothingSent(s),
				reasonHas(s, "a handoff brief to "+altCandidate+" may have been delivered")))

			w.Advance(5 * time.Minute)
			route := "primary"
			if follow {
				s = w.Control("retarget", altCandidate)
				w.Check(s, "retarget", exit(s, 0))
				route = altCandidate
			}
			s = w.Control("resume")
			out := s.Result.Stdout
			w.Check(s, "resume names the settled brief and the route", all(exit(s, 0),
				check(strings.Contains(out, "the handoff brief to "+altCandidate+" is settled as delivered"), "resume said: %q", out),
				check(strings.Contains(out, "the loop continues on "+route+"; no route is briefed on the next check"), "resume said: %q", out),
			))

			w.Advance(time.Minute)
			s = w.Tick()
			w.Check(s, "the next check briefs no fallback", all(holds(s), nothingSentTo(s, altThread), nothingSentTo(s, "thr_example_third")))
			if follow {
				w.Check(s, "the loop is on the briefed fallback", targetIs(s, altCandidate, altThread))
			} else {
				w.Check(s, "the loop stays on the primary", all(targetIs(s, "primary", primaryThread), nothingSent(s)))
			}
			w.Check(s, "the second fallback was never briefed", journeySends(w, "thr_example_third"))
		})
	}
}

const setupWakeAttempts = 3

func (w *World) setupWake(thread string) *Step {
	w.t.Helper()
	for attempt := 1; ; attempt++ {
		s := w.Tick()
		again, failure := setupWakeVerdict(s, thread, attempt)
		if failure != "" {
			w.t.Fatalf("%s in %s at %s", failure, w.Name, w.stamp())
		}
		if !again {
			return s
		}
		w.t.Logf("setup check %d at %s found the provider retry state unverified; running it again", attempt, w.stamp())
		w.Advance(time.Minute)
	}
}

func setupWakeVerdict(s *Step, thread string, attempt int) (again bool, failure string) {
	if s.action() == "wake" {
		if err := sentExactly(s, Send{Kind: "tell", Thread: thread, Mode: "auto"}); err != nil {
			return false, fmt.Sprintf("SETUP FAILURE: the setup check woke the session but %v", err)
		}
		return false, ""
	}
	if s.reason() != "provider retry state unverified" {
		return false, fmt.Sprintf("SETUP FAILURE: the setup check did not wake %s: exit %d, action %q (%s)\n%s", thread, s.Result.Code, s.action(), s.reason(), s.Result.Stderr)
	}
	if attempt >= setupWakeAttempts {
		return false, fmt.Sprintf("ENVIRONMENT FAILURE: each of %d setup checks found the provider retry state unverified, so a bb read the stand-in serves failed every time. This says nothing about the product. Last check's error output:\n%s", attempt, s.Result.Stderr)
	}
	return true, ""
}

func TestSetupWakeRunsAgainAfterAFailedRead(t *testing.T) {
	t.Parallel()
	w := NewWorld(t, scenarioStart)
	w.Init()
	w.Thread(primaryThread)
	w.Control("enable")
	w.Advance(time.Minute)
	if err := os.WriteFile(filepath.Join(w.world, "fail.log"), []byte("2"), 0o600); err != nil {
		t.Fatal(err)
	}
	start := w.Now
	s := w.setupWake(primaryThread)
	if s.action() != "wake" || w.Now.Sub(start) != 2*time.Minute {
		t.Fatalf("action %q after %s", s.action(), w.Now.Sub(start))
	}
}

func TestSetupWakeVerdict(t *testing.T) {
	tell := Send{Kind: "tell", Thread: primaryThread, Mode: "auto"}
	step := func(action, reason string, sent ...Send) *Step {
		return &Step{Tick: map[string]any{"action": action, "reason": reason}, Sent: sent}
	}
	for name, c := range map[string]struct {
		s       *Step
		attempt int
		again   bool
		failure string
	}{
		"woke":                   {step("wake", "idle", tell), 1, false, ""},
		"woke and sent another":  {step("wake", "idle", tell, tell), 1, false, "SETUP FAILURE: the setup check woke the session but"},
		"did not wake":           {step("none", "active"), 1, false, "SETUP FAILURE: the setup check did not wake"},
		"read failed":            {step("none", "provider retry state unverified"), 1, true, ""},
		"read failed every time": {step("none", "provider retry state unverified"), setupWakeAttempts, false, "ENVIRONMENT FAILURE"},
	} {
		again, failure := setupWakeVerdict(c.s, primaryThread, c.attempt)
		if again != c.again || !strings.HasPrefix(failure, c.failure) || (c.failure == "") != (failure == "") {
			t.Errorf("%s: again %v, failure %q", name, again, failure)
		}
	}
}
