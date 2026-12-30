package supervise

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/report"
)

type holdFleet struct {
	t    *testing.T
	dir  string
	reg  string
	away bool
}

func newHoldFleet(t *testing.T) *holdFleet {
	for _, name := range []string{"KEEPGOING_REPORT_URL", "LOOPTENDER_REPORT_URL", "LOOPTENDER_TELEGRAM_CHAT_ID"} {
		t.Setenv(name, "")
	}
	return &holdFleet{t: t, dir: holdsDir(t), reg: filepath.Join(t.TempDir(), "registry")}
}

func (f *holdFleet) enroll(w *world) *world {
	f.t.Helper()
	loop := &w.cfg.Loop
	loop.Report = &config.Report{Events: []string{"await_user"}, Format: "standard", Scheme: "standard-webhooks", URLEnv: "LOOPTENDER_REPORT_URL", SecretEnv: "LOOPTENDER_REPORT_SECRET", SecretFile: "/example/report.env"}
	dir := f.t.TempDir()
	path := filepath.Join(dir, config.FileName)
	raw, err := yaml.Marshal(map[string]any{"version": 1, "loop": map[string]any{"name": loop.Name, "state_dir": loop.StateDir, "adapter": "bb", "provider": loop.Provider,
		"account": loop.Account, "prompt": "Keep going.", "bb": map[string]any{"cli": "bb", "thread": "thr_example_" + loop.Name}}})
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		f.t.Fatal(err)
	}
	if _, err := config.Load(path); err != nil {
		f.t.Fatal(err)
	}
	if _, err := registry.Add(f.reg, loop.Name, path, loop.StateDir); err != nil {
		f.t.Fatal(err)
	}
	return w
}

func (f *holdFleet) idle(name, account string) *world {
	w, _ := idleWorld(f.t, name, account)
	return f.enroll(w)
}

func (f *holdFleet) tick(w *world, minute int, reporter report.Reporter) Result {
	f.t.Helper()
	opts := w.opts(t0.Add(time.Duration(minute) * time.Minute))
	opts.ProviderRestrictionsDir, opts.RegistryDir = f.dir, f.reg
	opts.Away = func() bool { return f.away }
	if reporter != nil {
		opts.Reporter = reporter
	}
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

func (f *holdFleet) held(w *world, minute, reports int) {
	f.t.Helper()
	if res := f.tick(w, minute, nil); res.Action != "await_user" {
		f.t.Fatalf("%s: %+v", w.cfg.Loop.Name, res)
	}
	if ctl, err := control.Load(w.cfg.Loop.StateDir); err != nil || !ctl.AwaitingUser {
		f.t.Fatalf("%s is not held: %v", w.cfg.Loop.Name, err)
	}
	if got := countEvent(w.reports, "await_user"); got != reports {
		f.t.Fatalf("%s sent %d reports, want %d", w.cfg.Loop.Name, got, reports)
	}
}

func (f *holdFleet) resume(w *world) {
	f.t.Helper()
	if _, err := control.Update(w.cfg.Loop.StateDir, func(c *control.File) { c.AwaitingUser, c.Note = false, "" }); err != nil {
		f.t.Fatal(err)
	}
}

func TestOneNoticeNamesEveryLoopAHoldCovers(t *testing.T) {
	f := newHoldFleet(t)
	export, _ := refusedWorld(t, "orchard-export", northAccount, onHold)
	f.enroll(export)
	docs, site := f.idle("orchard-docs", southAccount), f.idle("orchard-site", northAccount)
	paused := f.idle("orchard-paused", northAccount)
	if _, err := control.Update(paused.cfg.Loop.StateDir, func(c *control.File) { c.Paused = true }); err != nil {
		t.Fatal(err)
	}
	asking := f.idle("orchard-asking", northAccount)
	if _, err := control.Update(asking.cfg.Loop.StateDir, func(c *control.File) { c.AwaitingUser, c.Note = true, "which name?" }); err != nil {
		t.Fatal(err)
	}
	codex, _ := idleWorld(t, "orchard-codex", "")
	codex.cfg.Loop.Provider = "codex"
	f.enroll(codex)

	f.held(export, 0, 1)
	e := export.reports[len(export.reports)-1]
	if got := e.Data["waitingLoops"]; !slices.Equal(got.([]string), []string{"orchard-docs", "orchard-site"}) || !strings.Contains(e.Text, "orchard-docs, orchard-site") {
		t.Fatalf("notice = %q %v", e.Text, e.Data)
	}
	f.held(docs, 1, 0)
	f.held(site, 2, 0)

	f.resume(docs)
	f.held(docs, 3, 1)

	late := f.idle("orchard-late", southAccount)
	f.held(late, 4, 1)
	f.resume(paused)
	if _, err := control.Update(paused.cfg.Loop.StateDir, func(c *control.File) { c.Paused = false }); err != nil {
		t.Fatal(err)
	}
	f.held(paused, 5, 1)
}

func TestOneNoticePerAccountHold(t *testing.T) {
	f := newHoldFleet(t)
	export, _ := refusedWorld(t, "orchard-export", northAccount, unpaid)
	f.enroll(export)
	site, _ := refusedWorld(t, "orchard-site", northAccount, unpaid)
	f.enroll(site)
	south := f.idle("orchard-docs", southAccount)
	f.held(export, 0, 1)
	if got := export.reports[len(export.reports)-1].Data["waitingLoops"]; !slices.Equal(got.([]string), []string{"orchard-site"}) {
		t.Fatalf("waiting = %v", got)
	}
	f.held(site, 1, 0)
	if res := f.tick(south, 2, nil); res.Action == "await_user" {
		t.Fatalf("another account held: %+v", res)
	}
}

func TestALoopAlreadyHoldingIsNamedAndReportsAfterItsResume(t *testing.T) {
	f := newHoldFleet(t)
	holdNorth(t, f.dir)
	site, docs := f.idle("orchard-site", northAccount), f.idle("orchard-docs", northAccount)
	if _, err := control.Update(site.cfg.Loop.StateDir, func(c *control.File) { c.AwaitingUser, c.Note = true, decide.AccountHeldReason }); err != nil {
		t.Fatal(err)
	}
	f.held(docs, 0, 1)
	if got := docs.reports[len(docs.reports)-1].Data["waitingLoops"]; !slices.Equal(got.([]string), []string{"orchard-site"}) {
		t.Fatalf("waiting = %v", got)
	}
	f.resume(site)
	f.held(site, 1, 1)
}

func TestAWiderRefusalIsToldAgain(t *testing.T) {
	f := newHoldFleet(t)
	export, _ := refusedWorld(t, "orchard-export", northAccount, onHold)
	f.enroll(export)
	site := f.idle("orchard-site", northAccount)
	f.held(export, 0, 1)
	if err := accounts.RecordProviderRestriction(f.dir, accounts.ProviderRestriction{Provider: "claude-code", Account: southAccount, RecordedAt: t0.Add(time.Minute), Loop: "orchard-docs", Evidence: &onHold}); err != nil {
		t.Fatal(err)
	}
	f.held(site, 2, 1)
}

func TestAHoldNobodyWasToldAboutIsStillReported(t *testing.T) {
	cases := map[string]func(t *testing.T, f *holdFleet, first, second *world) report.Reporter{
		"the first report failed": func(*testing.T, *holdFleet, *world, *world) report.Reporter { return failingReporter{} },
		"away mode has its own notices": func(_ *testing.T, f *holdFleet, _, _ *world) report.Reporter {
			f.away = true
			return nil
		},
		"another secret file": func(_ *testing.T, _ *holdFleet, _, second *world) report.Reporter {
			second.cfg.Loop.Report.SecretFile = "/example/other.env"
			return nil
		},
		"no secret file": func(_ *testing.T, _ *holdFleet, first, second *world) report.Reporter {
			first.cfg.Loop.Report.SecretFile, second.cfg.Loop.Report.SecretFile = "", ""
			return nil
		},
		"the destination comes from the environment": func(t *testing.T, _ *holdFleet, _, _ *world) report.Reporter {
			t.Setenv("LOOPTENDER_REPORT_URL", "https://hooks.example.com/one")
			return nil
		},
		"the format carries no names": func(_ *testing.T, _ *holdFleet, first, second *world) report.Reporter {
			first.cfg.Loop.Report.Format, second.cfg.Loop.Report.Format = "ntfy", "ntfy"
			return nil
		},
		"the first loop does not report holds": func(_ *testing.T, _ *holdFleet, first, _ *world) report.Reporter {
			first.cfg.Loop.Report.Events = []string{"error"}
			return nil
		},
		"the record is damaged": func(t *testing.T, f *holdFleet, _, _ *world) report.Reporter {
			if err := os.WriteFile(filepath.Join(f.dir, accounts.HoldNoticesFileName), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			return nil
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := newHoldFleet(t)
			first, _ := refusedWorld(t, "orchard-export", northAccount, onHold)
			f.enroll(first)
			second := f.idle("orchard-site", northAccount)
			reporter := change(t, f, first, second)
			if res := f.tick(first, 0, reporter); res.Reason != decide.RestrictedReason {
				t.Fatalf("first: %+v", res)
			}
			f.held(second, 1, 1)
		})
	}
}
