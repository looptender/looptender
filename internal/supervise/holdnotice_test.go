package supervise

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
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
	t     *testing.T
	dir   string
	reg   string
	away  bool
	paths map[string]string
}

func newHoldFleet(t *testing.T) *holdFleet {
	for _, name := range []string{"EXAMPLE_URL", "LOOPTENDER_WEBHOOK_URL", "KEEPGOING_WEBHOOK_URL", "LOOPTENDER_WEBHOOK_SECRET", "KEEPGOING_WEBHOOK_SECRET", "LOOPTENDER_TELEGRAM_CHAT_ID", "LOOPTENDER_TELEGRAM_BOT_TOKEN", "LOOPTENDER_TELEGRAM_API_URL"} {
		t.Setenv(name, "")
	}
	return &holdFleet{t: t, dir: holdsDir(t), reg: filepath.Join(t.TempDir(), "registry"), paths: map[string]string{}}
}

func (f *holdFleet) enroll(w *world) *world {
	f.t.Helper()
	loop := &w.cfg.Loop
	loop.Report = &config.Report{Events: []string{"await_user"}, Format: "standard", Scheme: "standard-webhooks", URLEnv: "EXAMPLE_URL", SecretEnv: "EXAMPLE_SECRET", SecretFile: "/example/report.env"}
	path := filepath.Join(f.t.TempDir(), config.FileName)
	f.write(w, path)
	if _, err := registry.Add(f.reg, loop.Name, path, loop.StateDir); err != nil {
		f.t.Fatal(err)
	}
	return w
}

func (f *holdFleet) write(w *world, path string) {
	f.t.Helper()
	loop := w.cfg.Loop
	doc := map[string]any{"name": loop.Name, "state_dir": loop.StateDir, "adapter": "bb", "provider": loop.Provider, "account": loop.Account, "prompt": "Keep going.",
		"bb": map[string]any{"cli": "bb", "thread": "thr_example_" + loop.Name}}
	if loop.Report != nil {
		doc["report"] = loop.Report
	}
	raw, err := yaml.Marshal(map[string]any{"version": 1, "loop": doc})
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		f.t.Fatal(err)
	}
	if _, err := config.Load(path); err != nil {
		f.t.Fatal(err)
	}
	f.paths[loop.Name] = path
}

func (f *holdFleet) report(w *world, change func(*config.Report)) {
	f.t.Helper()
	change(w.cfg.Loop.Report)
	f.write(w, f.paths[w.cfg.Loop.Name])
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
		"no secret file": func(_ *testing.T, f *holdFleet, first, second *world) report.Reporter {
			for _, w := range []*world{first, second} {
				f.report(w, func(r *config.Report) { r.SecretFile = "" })
			}
			return nil
		},
		"the destination comes from the environment": func(t *testing.T, _ *holdFleet, _, _ *world) report.Reporter {
			t.Setenv("EXAMPLE_URL", "https://hooks.example.com/one")
			return nil
		},
		"the format carries no names": func(_ *testing.T, f *holdFleet, first, second *world) report.Reporter {
			for _, w := range []*world{first, second} {
				f.report(w, func(r *config.Report) { r.Format, r.Scheme = "ntfy", "bearer" })
			}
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

func TestANoticeNamesOnlyLoopsThatReportToTheSamePlace(t *testing.T) {
	telegram := func(r *config.Report) {
		r.Format, r.Scheme, r.URLEnv, r.SecretEnv, r.SecretFile = "telegram", "telegram-bot", "LOOPTENDER_TELEGRAM_API_URL", "LOOPTENDER_TELEGRAM_BOT_TOKEN", ""
	}
	same := func(*config.Report) {}
	for name, c := range map[string]struct {
		first, second func(*config.Report)
		none, holding bool
		named         bool
	}{
		"the same secret file":              {first: same, second: same, named: true},
		"the same paired Telegram chat":     {first: telegram, second: telegram, named: true},
		"another secret file":               {first: same, second: func(r *config.Report) { r.SecretFile = "/example/other.env" }},
		"another secret file, held already": {first: same, second: func(r *config.Report) { r.SecretFile = "/example/other.env" }, holding: true},
		"another address in the same file":  {first: same, second: func(r *config.Report) { r.URLEnv = "EXAMPLE_OTHER_URL" }},
		"ntfy":                              {first: same, second: func(r *config.Report) { r.Format, r.Scheme = "ntfy", "bearer" }},
		"Telegram beside a webhook":         {first: same, second: telegram},
		"Telegram with a file of its own": {first: telegram, second: func(r *config.Report) {
			telegram(r)
			r.SecretFile = "/example/telegram.env"
		}},
		"holds are not reported": {first: same, second: func(r *config.Report) { r.Events = []string{"error"} }},
		"no report at all":       {first: same, none: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newHoldFleet(t)
			first, _ := refusedWorld(t, "orchard-export", northAccount, onHold)
			f.enroll(first)
			f.report(first, c.first)
			second := f.idle("orchard-site", northAccount)
			if c.none {
				second.cfg.Loop.Report = nil
				f.write(second, f.paths["orchard-site"])
			} else {
				f.report(second, c.second)
			}
			if c.holding {
				if _, err := control.Update(second.cfg.Loop.StateDir, func(ctl *control.File) { ctl.AwaitingUser, ctl.Note = true, decide.ProviderRestrictedReason }); err != nil {
					t.Fatal(err)
				}
			}
			f.held(first, 0, 1)
			e := first.reports[len(first.reports)-1]
			if _, listed := e.Data["waitingLoops"]; listed != c.named || strings.Contains(e.Text, "orchard-site") != c.named {
				t.Fatalf("named = %v, want %v: %q %v", listed, c.named, e.Text, e.Data)
			}
			if c.holding {
				f.resume(second)
			}
			want := 1
			if c.named {
				want = 0
			}
			f.held(second, 1, want)
		})
	}
}

func TestADestinationFromTheEnvironmentIsNeverShared(t *testing.T) {
	newHoldFleet(t)
	webhook := &config.Report{Events: []string{"await_user"}, Format: "standard", Scheme: "standard-webhooks", URLEnv: "EXAMPLE_URL", SecretEnv: "EXAMPLE_SECRET", SecretFile: "/example/report.env"}
	chat := &config.Report{Events: []string{"await_user"}, Format: "telegram", Scheme: "telegram-bot", URLEnv: "EXAMPLE_API", SecretEnv: "EXAMPLE_TOKEN"}
	if sharedChannel(webhook) == "" || sharedChannel(chat) == "" {
		t.Fatal("a plain destination is not shared")
	}
	for r, names := range map[*config.Report][]string{
		webhook: {"EXAMPLE_URL", "EXAMPLE_SECRET", "LOOPTENDER_WEBHOOK_URL", "KEEPGOING_WEBHOOK_URL"},
		chat:    {"EXAMPLE_API", "EXAMPLE_TOKEN", "LOOPTENDER_TELEGRAM_BOT_TOKEN", "LOOPTENDER_TELEGRAM_API_URL", "LOOPTENDER_TELEGRAM_CHAT_ID"},
	} {
		for _, name := range names {
			t.Run(r.Format+" "+name, func(t *testing.T) {
				t.Setenv(name, "https://hooks.example.com/one")
				if sharedChannel(r) != "" {
					t.Error("shared")
				}
			})
		}
		for _, clear := range []func(*config.Report){func(r *config.Report) { r.URLEnv = "" }, func(r *config.Report) { r.SecretEnv = "" }} {
			unnamed := *r
			clear(&unnamed)
			if sharedChannel(&unnamed) != "" {
				t.Errorf("%s: a report without a variable name is shared: %+v", r.Format, unnamed)
			}
		}
	}
}

func TestTelegramPairedInAnotherStateFolderIsAnotherPlace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the state folder does not follow HOME")
	}
	newHoldFleet(t)
	chat := &config.Report{Events: []string{"await_user"}, Format: "telegram", Scheme: "telegram-bot", URLEnv: "EXAMPLE_API", SecretEnv: "EXAMPLE_TOKEN"}
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", t.TempDir())
	before := sharedChannel(chat)
	t.Setenv("HOME", t.TempDir())
	if after := sharedChannel(chat); before == "" || after == before {
		t.Fatalf("before %q after %q", before, after)
	}
}

func TestANamedLoopThatHoldsMuchLaterReports(t *testing.T) {
	f := newHoldFleet(t)
	export, _ := refusedWorld(t, "orchard-export", northAccount, onHold)
	f.enroll(export)
	site := f.idle("orchard-site", northAccount)
	f.held(export, 0, 1)
	f.held(site, 60*24*21, 1)
}

func TestANamedLoopThatAPersonResumedReports(t *testing.T) {
	f := newHoldFleet(t)
	export, _ := refusedWorld(t, "orchard-export", northAccount, onHold)
	f.enroll(export)
	site := f.idle("orchard-site", northAccount)
	f.held(export, 0, 1)
	personResumes(t, site, t0.Add(time.Minute))
	f.held(site, 2, 1)
}

func TestLoopsThatReportAtOnceReportAgainAfterAResume(t *testing.T) {
	f := newHoldFleet(t)
	holdNorth(t, f.dir)
	docs, site := f.idle("orchard-docs", northAccount), f.idle("orchard-site", northAccount)
	f.tick(docs, 0, reporterFunc(func(ctx context.Context, e report.Event) error {
		if e.Type == "await_user" {
			f.held(site, 0, 1)
		}
		return docs.Report(ctx, e)
	}))
	for i, w := range []*world{docs, site} {
		f.resume(w)
		f.held(w, i+1, 2)
	}
}

type reporterFunc func(context.Context, report.Event) error

func (r reporterFunc) Report(ctx context.Context, e report.Event) error { return r(ctx, e) }
