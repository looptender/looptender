package scenario

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const (
	firstAccount  = "example-a"
	secondAccount = "example-b"
)

var accountProviders = map[string]string{"claude": "claude-code", "codex": "codex"}

func (w *World) addAccount(provider, label string) string {
	w.t.Helper()
	dir := filepath.Join(w.Root, "accounts", label)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		w.t.Fatal(err)
	}
	r := w.Must("accounts", "add", "--provider", provider, "--selection", "explicit_directory",
		"--account-dir", dir, "--label", label, "--json")
	var added struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(r.Stdout), &added); err != nil || added.ID == "" {
		w.t.Fatalf("accounts add %s: %v\n%s", label, err, r.Stdout)
	}
	return added.ID
}

func (w *World) AccountMode(label, mode string) {
	w.t.Helper()
	path := filepath.Join(w.world, "account."+label)
	if mode == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			w.t.Fatal(err)
		}
		return
	}
	if err := os.WriteFile(path, []byte(mode), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func accountLoop(t *testing.T, cli string, switchBack bool) (*World, string) {
	w := NewWorld(t, scenarioStart)
	provider := accountProviders[cli]
	first := w.addAccount(provider, firstAccount)
	second := w.addAccount(provider, secondAccount)
	dir := filepath.Join(w.Root, "setup")
	w.Must("init", "--non-interactive", "--name", "example-loop", "--agent", cli, "--account", first,
		"--project", w.Project, "--directory", dir, "--task", scenarioTask)
	w.Config = initConfig(dir)
	w.Headless = cli
	w.Must("fallbacks", "add", "-c", w.Config, "--non-interactive", "--confirm-second-account", "--agent", cli, "--account", second, "--enable-handoff")
	w.EditConfig(func(loop map[string]any) {
		loop["report"] = map[string]any{"events": []string{"handoff", "switch_back", "await_user", "stop"}, "timeout": "5s"}
		if switchBack {
			loop["switch_back"] = map[string]any{"enabled": true}
		}
	})
	return w, cli + "-" + secondAccount
}

func turnsOn(s *Step, cli, account, session string) error {
	var got []string
	for _, m := range s.Sent {
		got = append(got, fmt.Sprintf("%s %s on %s resuming %q", m.Kind, m.Thread, m.Account, m.Mode))
	}
	want := fmt.Sprintf("[turn %s on %s resuming %q]", cli, account, session)
	return check(fmt.Sprint(got) == want, "sent %v, want %s", got, want)
}

func probedOn(s *Step, accounts ...string) error {
	return check(fmt.Sprint(s.ProbedOn) == fmt.Sprint(accounts), "probed on %v %v, want %v", s.ProbedOn, s.Probes, accounts)
}

func notProbedOn(s *Step, account string) error {
	for _, a := range s.ProbedOn {
		if a == account {
			return fmt.Errorf("probed on %s", account)
		}
	}
	return nil
}

func onAccount(s *Step, target, account string) error {
	return check(s.Status.Target == target && s.Status.TargetAgent.Account.Label == account,
		"status target %s on %q, want %s on %q", s.Status.Target, s.Status.TargetAgent.Account.Label, target, account)
}

func turnsByAccount(w *World) map[string]int {
	n := map[string]int{}
	for _, st := range w.Journal {
		for _, m := range st.Sent {
			if m.Kind == "turn" {
				n[m.Account]++
			}
		}
	}
	return n
}

func (w *World) work(msg string, d time.Duration) *Step {
	w.t.Helper()
	w.Commit(msg)
	w.Advance(d)
	return w.Tick()
}

func firstTurns(w *World, cli string) {
	w.t.Helper()
	w.Control("enable")
	w.Advance(time.Minute)
	s := w.Tick()
	w.Check(s, "first check starts a turn on the first account", all(
		action(s, "wake"), turnsOn(s, cli, firstAccount, ""), probedOn(s, secondAccount),
		noReports(s), holds(s), onAccount(s, "primary", firstAccount),
	))
	s = w.work("feat: fictional first step", 10*time.Minute)
	w.Check(s, "the turn succeeded and the next resumes it on the first account", all(
		action(s, "wake"), turnsOn(s, cli, firstAccount, headlessSession), probedOn(s), noReports(s), onAccount(s, "primary", firstAccount),
	))
}

func limitOnFirst(w *World, cli string) {
	w.t.Helper()
	w.AccountMode(firstAccount, "limit")
	s := w.work("feat: fictional second step", 10*time.Minute)
	w.Check(s, "the turn that meets the limit runs on the first account", all(
		action(s, "wake"), turnsOn(s, cli, firstAccount, headlessSession), onAccount(s, "primary", firstAccount),
	))
}

func TestScenarioAccountSwitch(t *testing.T) {
	t.Parallel()
	for _, cli := range []string{"claude", "codex"} {
		for _, switchBack := range []bool{false, true} {
			name := cli + "/switch_back off (default)"
			if switchBack {
				name = cli + "/switch_back on"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				runAccountSwitch(t, cli, switchBack)
			})
		}
	}
}

func runAccountSwitch(t *testing.T, cli string, switchBack bool) {
	w, fallback := accountLoop(t, cli, switchBack)
	firstTurns(w, cli)
	limitOnFirst(w, cli)

	w.Advance(5 * time.Minute)
	s := w.Tick()
	w.Check(s, "a structured limit moves the loop to the second account", all(
		action(s, "handoff"), reasonHas(s, "rate_limit"), probedOn(s, secondAccount),
		turnsOn(s, cli, secondAccount, ""), sentContains(s, scenarioTask),
		reported(s, "keepgoing.handoff"), holds(s), onAccount(s, fallback, secondAccount),
	))

	s = w.work("feat: fictional step on the second account", 10*time.Minute)
	w.Check(s, "work continues on the second account", all(
		action(s, "wake"), turnsOn(s, cli, secondAccount, headlessSession), noReports(s), holds(s),
		onAccount(s, fallback, secondAccount),
	))
	w.Check(s, "the first account is not used while it is limited", notProbedOn(s, firstAccount))

	s = w.work("feat: another fictional step on the second account", time.Hour)
	w.Check(s, "no return while the first account is still limited", all(
		action(s, "wake"), turnsOn(s, cli, secondAccount, headlessSession), onAccount(s, fallback, secondAccount),
	))

	w.AccountMode(firstAccount, "")
	w.Advance(5 * time.Hour)
	s = w.work("feat: fictional step after the reset", 10*time.Minute)
	if !switchBack {
		w.Check(s, "with switch_back off the loop stays on the second account after the reset", all(
			action(s, "wake"), turnsOn(s, cli, secondAccount, headlessSession), notProbedOn(s, firstAccount),
			noReports(s), holds(s), onAccount(s, fallback, secondAccount),
		))
		for i := 0; i < 3; i++ {
			s = w.work(fmt.Sprintf("feat: fictional later step %d", i+1), 2*time.Hour)
			w.Check(s, "still on the second account, the first never probed", all(
				turnsOn(s, cli, secondAccount, headlessSession), notProbedOn(s, firstAccount), onAccount(s, fallback, secondAccount),
			))
		}
		w.Check(s, "turns per account", check(fmt.Sprint(turnsByAccount(w)) == fmt.Sprintf("map[%s:3 %s:7]", firstAccount, secondAccount),
			"turns per account %v", turnsByAccount(w)))
		return
	}
	w.Check(s, "with switch_back on the loop returns to the first account after the reset", all(
		action(s, "switch_back"), probedOn(s, firstAccount), turnsOn(s, cli, firstAccount, headlessSession),
		reported(s, "keepgoing.switch_back"), holds(s), onAccount(s, "primary", firstAccount),
	))
	s = w.work("feat: fictional step back on the first account", 10*time.Minute)
	w.Check(s, "work continues on the first account", all(
		action(s, "wake"), turnsOn(s, cli, firstAccount, headlessSession), noReports(s), onAccount(s, "primary", firstAccount),
	))
	w.Check(s, "turns per account", check(fmt.Sprint(turnsByAccount(w)) == fmt.Sprintf("map[%s:5 %s:3]", firstAccount, secondAccount),
		"turns per account %v", turnsByAccount(w)))
}

func TestScenarioAccountSwitchNeverMoves(t *testing.T) {
	t.Parallel()
	for _, cli := range []string{"claude", "codex"} {
		for _, c := range []struct {
			name   string
			run    func(w *World, cli, fallback string)
			second int
		}{
			{"refused", neverMovesOnRefusal, 0},
			{"restricted", neverMovesOnRestriction, 0},
			{"unknown", neverMovesOnUnknown, 0},
			{"pause then resume", pauseWinsOverHandoff, 1},
			{"stop", stopWinsOverHandoff, 0},
		} {
			t.Run(cli+"/"+c.name, func(t *testing.T) {
				t.Parallel()
				w, fallback := accountLoop(t, cli, true)
				firstTurns(w, cli)
				c.run(w, cli, fallback)
				w.Check(w.Journal[len(w.Journal)-1], "turns on the second account", check(turnsByAccount(w)[secondAccount] == c.second,
					"turns per account %v, want %d on %s", turnsByAccount(w), c.second, secondAccount))
			})
		}
	}
}

func stayedOnFirst(s *Step) error {
	return all(onAccount(s, "primary", firstAccount), notReported(s, "keepgoing.handoff"))
}

func notReported(s *Step, typ string) error {
	for _, r := range s.Reports {
		if r.Type == typ {
			return fmt.Errorf("reported %s", typ)
		}
	}
	return nil
}

func neverMovesOnRefusal(w *World, cli, _ string) {
	w.AccountMode(firstAccount, "refused")
	s := w.work("feat: fictional step before the refusal", 10*time.Minute)
	w.Check(s, "the refused turn runs on the first account", turnsOn(s, cli, firstAccount, headlessSession))
	continued := 0
	for i := 0; i < 40 && !s.Status.Control.AwaitingUser; i++ {
		w.Advance(15 * time.Minute)
		s = w.Tick()
		w.Check(s, "a refusal never moves", all(stayedOnFirst(s), notProbedOn(s, secondAccount)))
		for _, m := range s.Sent {
			continued++
			w.Check(s, "a refused turn is continued in the same session on the first account", check(m.Account == firstAccount && m.Mode == headlessSession,
				"sent %s on %s resuming %q", m.Kind, m.Account, m.Mode))
		}
	}
	w.Check(s, "ten refusals in a row hold the loop for a person", all(
		holds(s, "awaitingUser"), reported(s, "keepgoing.await_user"), stayedOnFirst(s),
		check(continued == 9, "%d continues after the first refusal, want 9", continued),
	))
	w.Advance(time.Hour)
	s = w.Tick()
	w.Check(s, "still held", all(action(s, "none"), nothingSent(s), holds(s, "awaitingUser"), stayedOnFirst(s)))
}

func neverMovesOnRestriction(w *World, cli, _ string) {
	w.AccountMode(firstAccount, "restricted")
	s := w.work("feat: fictional step before the restriction", 10*time.Minute)
	w.Check(s, "the restricted turn runs on the first account", turnsOn(s, cli, firstAccount, headlessSession))
	w.Advance(5 * time.Minute)
	s = w.Tick()
	w.Check(s, "a restriction holds for a person and never moves", all(
		nothingSent(s), notProbedOn(s, secondAccount), holds(s, "awaitingUser"), reported(s, "keepgoing.await_user"), stayedOnFirst(s),
	))
	for i := 0; i < 3; i++ {
		w.Advance(time.Hour)
		s = w.Tick()
		w.Check(s, "still held", all(action(s, "none"), nothingSent(s), holds(s, "awaitingUser"), stayedOnFirst(s)))
	}
}

func neverMovesOnUnknown(w *World, cli, _ string) {
	w.AccountMode(firstAccount, "unknown")
	s := w.work("feat: fictional step before the unknown error", 10*time.Minute)
	w.Check(s, "the failing turn runs on the first account", turnsOn(s, cli, firstAccount, headlessSession))
	for i := 0; i < 8 && !s.Status.Control.AwaitingUser; i++ {
		w.Advance(15 * time.Minute)
		s = w.Tick()
		w.Check(s, "an unknown error never moves", all(stayedOnFirst(s), notProbedOn(s, secondAccount)))
		for _, m := range s.Sent {
			w.Check(s, "a re-prompt goes to the same session on the first account", check(m.Account == firstAccount && m.Mode == headlessSession,
				"sent %s on %s resuming %q", m.Kind, m.Account, m.Mode))
		}
	}
	w.Check(s, "after the re-prompts a person is asked", all(holds(s, "awaitingUser"), stayedOnFirst(s)))
}

func pauseWinsOverHandoff(w *World, cli, fallback string) {
	limitOnFirst(w, cli)
	w.Control("pause")
	w.Advance(5 * time.Minute)
	s := w.Tick()
	w.Check(s, "pause wins over a due handoff", all(nothingSent(s), probedOn(s), holds(s, "paused"), stayedOnFirst(s)))
	w.Advance(time.Hour)
	s = w.Tick()
	w.Check(s, "still paused", all(nothingSent(s), probedOn(s), holds(s, "paused"), stayedOnFirst(s)))
	w.Control("resume")
	w.Advance(5 * time.Minute)
	s = w.Tick()
	w.Check(s, "after resume the handoff the pause held back happens", all(
		action(s, "handoff"), probedOn(s, secondAccount), turnsOn(s, cli, secondAccount, ""), onAccount(s, fallback, secondAccount),
	))
}

func stopWinsOverHandoff(w *World, cli, _ string) {
	limitOnFirst(w, cli)
	s := w.Control("stop")
	w.Check(s, "stop is accepted", exit(s, 0))
	w.Advance(5 * time.Minute)
	s = w.Tick()
	w.Check(s, "stop wins over a due handoff", all(nothingSent(s), probedOn(s), holds(s, "stop"), stayedOnFirst(s)))
	for i := 0; i < 3; i++ {
		w.Advance(time.Hour)
		s = w.Tick()
		w.Check(s, "stopped", all(nothingSent(s), probedOn(s), holds(s, "stop"), stayedOnFirst(s)))
	}
}
