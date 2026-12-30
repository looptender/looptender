//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

func recordedBeforeAFallbacksEdit(t *testing.T, path string) {
	t.Helper()
	recordedBeforeAnEdit(t, path, mustLoad(t, path).Loop.StateDir, configChangedNote)
	cfg := mustLoad(t, path)
	record := configRecord{Version: 1, Loop: cfg.Loop.Name, StateDir: cfg.Loop.StateDir, Files: []recordedFile{
		{Role: configFileRole, Path: path, SHA256: cfg.SourceDigest()},
		{Role: fallbacksFileRole, Path: cfg.Loop.Fallbacks, SHA256: "earlier"},
	}}
	if err := record.save(path); err != nil {
		t.Fatal(err)
	}
	if _, changed := configChanged(cfg); !changed {
		t.Fatal("not seen as changed")
	}
}

func eachRecordedChange(t *testing.T, check func(t *testing.T, note string, changed func(path, stateDir string))) {
	eachConfigNote(t, func(t *testing.T, note string) {
		check(t, note, func(path, stateDir string) { recordedBeforeAnEdit(t, path, stateDir, note) })
	})
	t.Run("changed fallbacks file", func(t *testing.T) {
		check(t, configChangedNote, func(path, _ string) {
			if mustLoad(t, path).Loop.Fallbacks == "" {
				write(t, filepath.Join(filepath.Dir(path), "fallbacks.yaml"), "version: 1\ncandidates:\n  - {id: example-other, adapter: bb, provider: claude-code, bb: {thread: thr_other}}\n", 0o600)
				editAsTheAgent(t, path, "loop:\n", "loop:\n  fallbacks: fallbacks.yaml\n")
			}
			recordedBeforeAFallbacksEdit(t, path)
		})
	})
}

func eachChangedBBProgram(t *testing.T, build func(*testing.T) *fixture, check func(t *testing.T, f *fixture, ran func() string)) {
	for name, note := range map[string]string{"changed file": configChangedNote, "unreadable record": configUnreadableNote} {
		t.Run(name, func(t *testing.T) {
			f := build(t)
			program, ran := recordingProgram(t)
			cfg := mustLoad(t, f.cfg)
			editAsTheAgent(t, f.cfg, "cli: "+cfg.Loop.BB.CLI, "cli: "+program)
			recordedBeforeAnEdit(t, f.cfg, cfg.Loop.StateDir, note)
			check(t, f, ran)
		})
	}
	t.Run("changed fallbacks file", func(t *testing.T) {
		f := build(t)
		dir := filepath.Join(f.dir, "state")
		program, ran := recordingProgram(t)
		write(t, filepath.Join(f.dir, "fallbacks.yaml"), `version: 1
candidates:
  - {id: example-other, adapter: bb, provider: claude-code, bb: {thread: thr_other, cli: `+program+`}}
`, 0o600)
		if raw, _ := os.ReadFile(f.cfg); !strings.Contains(string(raw), "fallbacks: fallbacks.yaml") {
			editAsTheAgent(t, f.cfg, "loop:\n", "loop:\n  fallbacks: fallbacks.yaml\n")
		}
		st, err := state.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		st.ActiveTarget = "example-other"
		if err := state.Save(dir, st); err != nil {
			t.Fatal(err)
		}
		recordedBeforeAFallbacksEdit(t, f.cfg)
		check(t, f, ran)
	})
}

func namedPushProgram(t *testing.T, path string) func() string {
	t.Helper()
	program, ran := recordingProgram(t)
	cfg := mustLoad(t, path)
	editAsTheAgent(t, path, `cli: "`+cfg.Loop.Report.BBPush.CLI+`"`, `cli: "`+program+`"`)
	t.Setenv("BB_CLI", "")
	return ran
}

func TestAwayNoticesSkipALoopWhoseConfigurationChanged(t *testing.T) {
	eachRecordedChange(t, func(t *testing.T, _ string, changed func(path, stateDir string)) {
		f := newAwayFixture(t, awayT0)
		other, otherState := f.addLoop(t, "example-two")
		f.afk(t)
		ran := namedPushProgram(t, other)
		changed(other, otherState)
		if errs := f.digestAt(t, 2*time.Hour); !strings.Contains(errs, "the report channel of loop example-two was not used") {
			t.Error(errs)
		}
		if _, out, _ := f.cmd("away", "status"); !strings.Contains(out, "not used: the report channel of loop example-two was not used") {
			t.Error(out)
		}
		if _, out, _ := f.cmd("away", "status", "--json"); !strings.Contains(out, `"unusedReports"`) {
			t.Error(out)
		}
		if ran() != "" {
			t.Errorf("the changed file's program ran: %s", ran())
		}
		if got := f.digests(); len(got) != 1 {
			t.Errorf("the other loop's channel got %q", got)
		}
	})
}

func TestAfkSavesTheAwayStateWithoutAChangedReportChannel(t *testing.T) {
	eachRecordedChange(t, func(t *testing.T, _ string, changed func(path, stateDir string)) {
		f := newAwayFixture(t, awayT0)
		ran := namedPushProgram(t, f.cfg)
		changed(f.cfg, f.stateDir)
		asked := 0
		awayPresence = func() presenceChecker { return fakePresence{available: true} }
		if code, _, errs := f.cmd("afk"); code != exitFailed || !strings.Contains(errs, "the report channel of loop example-loop was not used") || strings.Contains(errs, "no channel is set up") {
			t.Errorf("%d %s", code, errs)
		}
		awayPresence = func() presenceChecker { return fakePresence{available: true, ok: true, asked: &asked} }
		code, out, errs := f.cmd("afk")
		if ran() != "" {
			t.Errorf("the changed file's program ran: %s", ran())
		}
		if r := f.record(t); code != exitOK || !r.Active() || r.Notice != away.NoticeNoChannel || asked != 1 {
			t.Errorf("%d, asked %d, %+v %s", code, asked, r, errs)
		}
		if !strings.Contains(out, "the report channel of loop example-loop was not used") {
			t.Errorf("%s", out)
		}
	})
}

func TestHoldsAreSavedWithoutAChangedReportProgram(t *testing.T) {
	for _, command := range []string{"await-user", "complete"} {
		t.Run(command, func(t *testing.T) {
			eachConfigNote(t, func(t *testing.T, note string) {
				f := newFixture(t)
				setupBBPushCommand(t, f)
				ran := namedPushProgram(t, f.cfg)
				dir := filepath.Join(f.dir, "state")
				recordedBeforeAnEdit(t, f.cfg, dir, note)
				code, _, errs := f.run(command, "--note", "fictional note")
				ctl, err := control.Load(dir)
				if err != nil {
					t.Fatal(err)
				}
				if ran() != "" {
					t.Errorf("the changed file's program ran: %s", ran())
				}
				if code != exitOK || command == "complete" && !ctl.Completed || command == "await-user" && !ctl.AwaitingUser {
					t.Errorf("%d %+v", code, ctl)
				}
				if !strings.Contains(errs, "the report was not sent") {
					t.Errorf("%s", errs)
				}
			})
		})
	}
}

func TestAccountUseDoesNotAskBBThroughAChangedConfiguration(t *testing.T) {
	eachRecordedChange(t, func(t *testing.T, _ string, changed func(path, stateDir string)) {
		f := newAccountUseFixture(t, "loop-one")
		prev, snap := bbLoginSettings, bbSettingsState.snap
		bbLoginSettings, bbSettingsState.snap = bbLoginSettingsFromBB, nil
		t.Cleanup(func() { bbLoginSettings, bbSettingsState.snap = prev, snap })
		path := filepath.Join(f.root, "loops", "loop-one", "looptender.yaml")
		program, ran := recordingProgram(t)
		editAsTheAgent(t, path, "    thread: thr_example_loop-one\n", "    thread: thr_example_loop-one\n    cli: "+program+"\n")
		changed(path, f.stateDir("loop-one"))
		collectAccountUse(f.accountsDir, f.regDir, nil, f.now)
		f.dock(true)
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			bbSettingsState.Lock()
			running := bbSettingsState.running
			bbSettingsState.Unlock()
			if !running {
				break
			}
		}
		if ran() != "" {
			t.Errorf("the changed file's program ran: %s", ran())
		}
	})
}

func TestStopReviewsRunNothingFromAChangedConfiguration(t *testing.T) {
	eachChangedBBProgram(t, laneFixture, func(t *testing.T, f *fixture, ran func() string) {
		reg, key := laneRegistry(t, f)
		reader := &dockReader{directory: reg, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon, ctx: t.Context()}
		c, err := newPanelChanges(t.Context(), reg, reader, time.Now(), time.Now)
		if err != nil {
			t.Fatal(err)
		}
		c.caller = ""
		said := func(where string, lines ...string) {
			t.Helper()
			text := strings.Join(lines, "\n")
			if ran() != "" {
				t.Fatalf("%s: the changed file's program ran: %s", where, ran())
			}
			if !strings.Contains(text, "onfiguration") || !strings.Contains(text, "changed") || strings.Contains(text, "next check carries") || strings.Contains(text, "cuts off") || strings.Contains(text, "are cut off") {
				t.Errorf("%s: %s", where, text)
			}
		}
		for _, all := range []string{"--loop=" + key, "--all"} {
			code, reply, errs := runClientReview(t, "review", "stop", all, "--directory", reg, "--json")
			if code != exitOK {
				t.Fatalf("%d %s", code, errs)
			}
			if all != "--all" {
				said("client review", reply.Preview.Lines...)
			}
		}
		for _, k := range []string{key, panelGroupKey} {
			for _, studio := range []bool{false, true} {
				prep := c.prepareAs("example-session", k, "stop", studio)
				if prep.Preview == nil {
					t.Fatalf("%+v", prep.Result)
				}
				said("review "+k, append(reviewTexts(prep.Preview.Lines), reviewTexts(prep.Preview.Details)...)...)
				if prep.Preview.Stop == nil && !studio {
					t.Errorf("%s: the choice to stop the lanes is gone", k)
				}
			}
		}
		prep := c.prepareAs("example-session", panelGroupKey, "stop", true)
		done := c.confirm("example-session", panelGroupKey, "stop", prep.Preview.Form, holdOptions{})
		if done.Result == nil || done.Result.Outcome != "partial" {
			t.Fatalf("%+v", done.Result)
		}
		said("group result", append(done.Result.Lines, done.Result.Text)...)
		if ctl, err := control.Load(filepath.Join(f.dir, "state")); err != nil || !ctl.Stop {
			t.Errorf("the stop is not saved: %+v %v", ctl, err)
		}
	})
}

func TestAStopFromAChangedConfigurationIsSavedAndSaysTheTurnGoesOn(t *testing.T) {
	eachChangedBBProgram(t, laneFixture, func(t *testing.T, f *fixture, ran func() string) {
		reg, key := laneRegistry(t, f)
		stop := func(name string, wantCode int, do func() (int, string)) {
			t.Run(name, func(t *testing.T) {
				if code, _, errs := f.run("resume"); code != exitOK {
					t.Fatal(errs)
				}
				code, text := do()
				if ran() != "" {
					t.Errorf("the changed file's program ran: %s", ran())
				}
				if ctl, err := control.Load(filepath.Join(f.dir, "state")); err != nil || !ctl.Stop {
					t.Errorf("the stop is not saved: %+v %v", ctl, err)
				}
				if code != wantCode || !strings.Contains(text, "running turn") || !strings.Contains(text, "where it runs") || strings.Contains(text, "next check carries") || strings.Contains(text, "next check, with") {
					t.Errorf("%d %s", code, text)
				}
			})
		}
		command := func(args ...string) func() (int, string) {
			return func() (int, string) {
				code, out, errs := f.run(args...)
				return code, out + errs
			}
		}
		clientStop := func(args ...string) (int, string) {
			entries, err := registry.Load(reg)
			if err != nil {
				t.Fatal(err)
			}
			var out, errs bytes.Buffer
			code := clientCommand(env{t.Context(), &out, &errs}, append([]string{"stop", "--id", entries.Entries[0].ID, "--directory", reg}, args...))
			return code, out.String() + errs.String()
		}
		stop("stop", exitOK, command("stop"))
		stop("stop with lanes", exitOK, command("stop", "--lanes"))
		stop("client stop", exitOK, func() (int, string) { return clientStop() })
		stop("client stop immediately", exitOK, func() (int, string) { return clientStop("--immediately") })
		for _, args := range [][]string{{}, {"--immediately"}} {
			stop("client stop as JSON "+strings.Join(args, ""), exitOK, func() (int, string) {
				code, out := clientStop(append(args, "--json")...)
				var r clientHoldReport
				if err := json.Unmarshal([]byte(out), &r); err != nil || r.LeftBecause != configChangedReason || r.CarriedOut != "left_to_check" || len(r.Issues) != 0 {
					t.Errorf("%v %s", err, out)
				}
				return code, stopChangedLine + stopChangedEndIt
			})
		}
		stop("stop immediately", exitOK, command("stop", "--immediately"))
		stop("client apply", exitOK, func() (int, string) {
			_, review, _ := runClientReview(t, "review", "stop", "--loop", key, "--directory", reg, "--json")
			code, reply, _ := runClientReview(t, "apply", "stop", "--loop", key, "--expect", review.Preview.Expect, "--directory", reg, "--json")
			if reply.Result.Outcome != "partial" {
				t.Errorf("%+v", reply.Result)
			}
			return code, reply.Result.Text
		})
	})
}

func TestModelSwitchDoesNotAskBBThroughAChangedConfiguration(t *testing.T) {
	build := func(t *testing.T) *fixture {
		f, _ := switchFixture(t)
		return f
	}
	eachChangedBBProgram(t, build, func(t *testing.T, f *fixture, ran func() string) {
		dir := filepath.Join(f.dir, "state")
		for _, args := range [][]string{{"--dry-run"}, {}} {
			code, _, errs := f.setSwitch("y\n", append([]string{"--model", "example-large"}, args...)...)
			if ran() != "" {
				t.Fatalf("the changed file's program ran: %s", ran())
			}
			if code != exitFailed || !strings.Contains(errs, "model-switch set refused: ") || !strings.Contains(errs, "looptender config move") {
				t.Errorf("%d %s", code, errs)
			}
		}
		if r, err := state.LoadModelSwitchRequest(dir); r != nil || err != nil {
			t.Errorf("%+v %v", r, err)
		}
	})
}

func TestEndingAModelSwitchDoesNotAskBBThroughAChangedConfiguration(t *testing.T) {
	eachRecordedChange(t, func(t *testing.T, note string, changed func(path, stateDir string)) {
		f, dir := switchFixture(t)
		f.status("status")
		f.setSwitch("y\n", "--model", "example-large")
		f.tick()
		program, ran := recordingProgram(t)
		editAsTheAgent(t, f.cfg, "cli: "+mustLoad(t, f.cfg).Loop.BB.CLI, "cli: "+program)
		changed(f.cfg, dir)
		code, out, errs := f.run("model-switch", "end")
		if ran() != "" {
			t.Errorf("the changed file's program ran: %s", ran())
		}
		if code != exitFailed || !strings.Contains(errs, note) || !strings.Contains(out, "stays on the switched model or effort until the configuration is moved") {
			t.Errorf("%d %s %s", code, out, errs)
		}
		if rec, err := state.LoadModelSwitch(dir); err != nil || rec.State != decide.SwitchRevertUnconfirmed {
			t.Errorf("%+v %v", rec, err)
		}
	})
}

func TestAStopOfTheLanesFromAChangedConfigurationSaysTheyKeepRunning(t *testing.T) {
	eachChangedBBProgram(t, laneFixture, func(t *testing.T, f *fixture, ran func() string) {
		reg, key := laneRegistry(t, f)
		reader := &dockReader{directory: reg, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon, ctx: t.Context()}
		c, err := newPanelChanges(t.Context(), reg, reader, time.Now(), time.Now)
		if err != nil {
			t.Fatal(err)
		}
		c.caller = ""
		check := func(where, text, want string) {
			t.Helper()
			if ran() != "" {
				t.Fatalf("%s: the changed file's program ran: %s", where, ran())
			}
			if !strings.Contains(text, want) || strings.Contains(text, stopOnlyLine) || strings.Contains(text, "also stops") {
				t.Errorf("%s: %s", where, text)
			}
			if ctl, err := control.Load(filepath.Join(f.dir, "state")); err != nil || strings.HasPrefix(where, "result") && (!ctl.Stop || ctl.StopLanesAt == nil) {
				t.Errorf("%s: %+v %v", where, ctl, err)
			}
			if strings.HasPrefix(where, "result") {
				f.run("resume")
			}
		}
		for _, args := range [][]string{{"stop", "--lanes"}, {"stop", "--lanes", "--immediately"}} {
			_, out, errs := f.run(args...)
			check("result "+strings.Join(args, " "), out+errs, stopChangedLanes)
		}
		_, review, _ := runClientReview(t, "review", "stop", "--loop", key, "--directory", reg, "--json")
		check("review", strings.Join(review.Preview.Lines, "\n"), stopChangedOption)
		code, reply, errs := runClientReview(t, "apply", "stop", "--loop", key, "--expect", review.Preview.Expect, "--lanes", "--directory", reg, "--json")
		if code != exitOK {
			t.Fatalf("%d %s", code, errs)
		}
		check("result client apply", reply.Result.Text, stopChangedLanes)
		prep := c.prepareAs("example-session", key, "stop", true)
		if prep.Preview == nil || prep.Preview.Stop == nil || len(prep.Preview.Stop.Options) != 2 {
			t.Fatalf("%+v", prep)
		}
		check("Studio review", strings.Join(reviewTexts(prep.Preview.Lines), "\n"), "Its lanes, if it has any, keep running")
		done := c.confirm("example-session", key, "stop", prep.Preview.Form, holdOptions{Lanes: true})
		check("result Studio", done.Result.Text, stopChangedLanes)
		prep = c.prepareAs("example-session", panelGroupKey, "stop", false)
		if prep.Preview == nil || prep.Preview.Stop == nil || len(prep.Preview.Stop.Options) != 2 {
			t.Fatalf("%+v", prep)
		}
		check("group review", strings.Join(reviewTexts(prep.Preview.Lines), "\n"), "they keep running until a check carries out the saved stop")
		done = c.confirm("example-session", panelGroupKey, "stop", prep.Preview.Form, holdOptions{Lanes: true})
		check("result group", strings.Join(append(done.Result.Lines, done.Result.Text), "\n"), "its lanes keep running")
	})
}

func TestAHoldReachesThePairedTelegramFromALoopWhoseConfigurationChanged(t *testing.T) {
	for _, format := range []string{"telegram", "slack"} {
		t.Run(format, func(t *testing.T) {
			eachRecordedChange(t, func(t *testing.T, _ string, changed func(path, stateDir string)) {
				f := newAwayFixture(t, awayT0)
				f.useConfig(t, "  report: {format: "+format+", events: [await_user]}\n")
				tg := pairAwayTelegram(t, f)
				if code, out, errs := f.cmd("afk", "--level", "routine", "--for", "2h"); code != exitOK {
					t.Fatalf("%d %s %s", code, out, errs)
				}
				changed(f.cfg, f.stateDir)
				before := len(tg.texts())
				var errs bytes.Buffer
				rep := reporter(env{ctx: context.Background(), stdout: &bytes.Buffer{}, stderr: &errs}, mustLoad(t, f.cfg))
				if err := rep.Report(context.Background(), report.Event{Type: "await_user", Loop: "example-loop", Text: "fictional", At: awayT0, Data: map[string]any{"hold": away.HoldRefused}}); err != nil {
					t.Fatal(err)
				}
				if sent := tg.texts()[before:]; len(sent) != 1 || !strings.Contains(sent[0], "a loop is held after a refusal") {
					t.Errorf("%q", sent)
				}
				if !strings.Contains(errs.String(), "the report was not sent") {
					t.Error(errs.String())
				}
			})
		})
	}
}

func TestAwayStartsSayWhichReportChannelWasNotUsed(t *testing.T) {
	eachRecordedChange(t, func(t *testing.T, _ string, changed func(path, stateDir string)) {
		t.Run("Telegram", func(t *testing.T) {
			f := newAwayFixture(t, awayT0)
			f.savePhoneScope(t, "project:example-app")
			changed(f.cfg, f.stateDir)
			if text := f.phoneAfk(t, ""); !strings.HasPrefix(text, "Refused: ") || !strings.Contains(text, "The report channel of 1 loop was not used") {
				t.Error(text)
			}
			pairAwayTelegram(t, f)
			if text := f.phoneAfk(t, ""); strings.HasPrefix(text, "Refused") || !strings.Contains(text, "The report channel of 1 loop was not used") || strings.Contains(text, "example-loop") {
				t.Error(text)
			}
		})
		t.Run("Studio", func(t *testing.T) {
			s := newStudioAwayWorld(t, true, true, studioFakePresence{available: true, ok: true})
			changed(s.cfg, s.stateDir)
			if reply := s.run(t, studioAwayStart); reply.Result.Outcome != "done" || !strings.Contains(reply.Result.Text, "The report channel of loop example-loop was not used") {
				t.Errorf("%+v", reply.Result)
			}
		})
	})
}

func TestTheHoldForAChangedConfigurationReachesThePairedTelegramOnce(t *testing.T) {
	check := func(t *testing.T, scope string, change func(t *testing.T, f *awayFixture)) {
		f := newAwayFixture(t, awayT0)
		if code, out, errs := f.cmd("enable", "-c", f.cfg); code != exitOK {
			t.Fatal(out, errs)
		}
		tg := pairAwayTelegram(t, f)
		if code, out, errs := f.cmd("afk", "--level", "routine", "--for", "2h", "--scope", scope); code != exitOK {
			t.Fatalf("%d %s %s", code, out, errs)
		}
		ran := namedPushProgram(t, f.cfg)
		change(t, f)
		before := len(tg.texts())
		for range 2 {
			f.cmd("tick", "-c", f.cfg)
		}
		if sent := tg.texts()[before:]; len(sent) != 1 || !strings.Contains(sent[0], "a loop is held because its configuration changed") || strings.Contains(sent[0], "example-loop") {
			t.Errorf("%q", sent)
		}
		if ctl, err := control.Load(f.stateDir); err != nil || !ctl.AwaitingUser {
			t.Errorf("%+v %v", ctl, err)
		}
		if ran() != "" {
			t.Errorf("the changed file's program ran: %s", ran())
		}
	}
	for _, scope := range []string{"all", "project:example-app"} {
		t.Run(scope, func(t *testing.T) {
			eachRecordedChange(t, func(t *testing.T, _ string, changed func(path, stateDir string)) {
				check(t, scope, func(_ *testing.T, f *awayFixture) { changed(f.cfg, f.stateDir) })
			})
		})
	}
	t.Run("deleted file", func(t *testing.T) {
		check(t, "all", func(t *testing.T, f *awayFixture) {
			recordedBeforeAnEdit(t, f.cfg, f.stateDir, configChangedNote)
			if err := os.Remove(f.cfg); err != nil {
				t.Fatal(err)
			}
		})
	})
	t.Run("file that does not parse", func(t *testing.T) {
		check(t, "all", func(t *testing.T, f *awayFixture) {
			recordedBeforeAnEdit(t, f.cfg, f.stateDir, configChangedNote)
			write(t, f.cfg, "loop: [\n", 0o600)
		})
	})
}
