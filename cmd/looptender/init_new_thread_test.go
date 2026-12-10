package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
)

func stubOffer(t *testing.T, offer *newThreadOffer) *bool {
	t.Helper()
	ran := false
	old := detectNewThreadOffer
	detectNewThreadOffer = func(context.Context, string, func(string) (string, error)) *newThreadOffer {
		ran = true
		return offer
	}
	t.Cleanup(func() { detectNewThreadOffer = old })
	return &ran
}

func bbInitArgs(f setupFixture) []string {
	return append(f.args(), "--agent", "bb", "--thread", "thr_example", "--provider", "claude-code")
}

func TestInitWizardOffersTheTakeover(t *testing.T) {
	for _, answer := range []string{"", "no"} {
		t.Run("answer "+answer, func(t *testing.T) {
			stubOffer(t, &newThreadOffer{Provider: "codex", Model: "example-codex-model"})
			f := newSetupFixture(t)
			args := []string{"--name", "example-loop", "--agent", "bb", "--thread", "thr_example", "--provider", "claude-code", "--group", "claude-code",
				"--project", f.project, "--directory", f.destination, "--task", "Complete the fictional task.", "--with-goal=false", "--routes", "own",
				"--wake-every", "1h", "--stall-after", "30m", "--backoff", "10m", "--interval", "5m", "--max-nudges", "3", "--max-reprompts", "3"}
			input := "\n" + answer + "\n\n\n\n\n\n"
			code, out, errOut := f.run(t, args, input)
			if code != 0 {
				t.Fatalf("%d %s\n%s", code, errOut, out)
			}
			q := strings.Index(out, "On a usage limit, start a new conversation on codex that takes over this loop")
			plan := strings.Index(out, "On a usage limit on claude-code: a new conversation on codex")
			if q < 0 || plan < 0 || plan > q {
				t.Fatalf("the plan is not said before the question (plan at %d, question at %d):\n%s", plan, q, out)
			}
			for _, want := range []string{"successor threads on codex (at most 5 per handoff)", "At most 3 new conversations", "a paid turn and a send against max_sends", "may stop at a permission question and wait for a person"} {
				if !strings.Contains(out[:q], want) {
					t.Fatalf("before the question, the plan lacks %q:\n%s", want, out[:q])
				}
			}
			cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
			if err != nil {
				t.Fatal(err)
			}
			if answer == "no" {
				if cfg.FallbackSet != nil || len(cfg.Loop.Errors.FailoverOn) != 0 {
					t.Fatalf("declined, but %+v", cfg.FallbackSet)
				}
				return
			}
			if cfg.FallbackSet == nil || len(cfg.FallbackSet.Candidates) != 1 || strings.Join(cfg.Loop.Errors.FailoverOn, ",") != "rate_limit" {
				t.Fatalf("%+v %v", cfg.FallbackSet, cfg.Loop.Errors.FailoverOn)
			}
			c := cfg.FallbackSet.Candidates[0]
			if c.ID != "new-conversation-codex" || !c.BB.NewThread || c.BB.Model != "example-codex-model" || c.Provider != "codex" || c.BB.NewThreadPermission() != "accept-edits" ||
				!c.BB.ChildrenFollow() || !c.BB.ReplacesChildren() || c.Probe.Kind != "codex" {
				t.Fatalf("%+v %+v", c, c.BB)
			}
			if !strings.Contains(out, "On a usage limit on claude-code: a new conversation on codex (example-codex-model, permission accept-edits)") {
				t.Fatalf("plan not printed:\n%s", out)
			}
		})
	}
}

func TestInitNewThreadFlags(t *testing.T) {
	ran := stubOffer(t, &newThreadOffer{Provider: "codex", Model: "example-codex-model"})
	f := newSetupFixture(t)
	if code, out, _ := f.run(t, append(bbInitArgs(f), "--dry-run"), ""); code != 0 || *ran || strings.Contains(out, "Takeover:") {
		t.Fatalf("detected without --detect-takeover: %d %t\n%s", code, *ran, out)
	}
	code, out, errOut := f.run(t, append(bbInitArgs(f), "--dry-run", "--detect-takeover"), "")
	if code != 0 || !strings.Contains(out, "Takeover: not set up. codex is usable") || !strings.Contains(out, "--new-thread-provider codex --new-thread-model example-codex-model") || !strings.Contains(errOut, "looptender fallbacks arm -c") {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	code, out, _ = f.run(t, append(bbInitArgs(f), "--dry-run", "--new-thread-provider", "codex", "--new-thread-model", "m", "--new-thread-permission-mode", "auto"), "")
	if code != 0 || !strings.Contains(out, "a new conversation on codex (m, permission auto)") || strings.Contains(out, "Takeover: not set up") {
		t.Fatalf("%d\n%s", code, out)
	}
	for name, extra := range map[string][]string{
		"own provider":     {"--new-thread-provider", "claude-code", "--new-thread-model", "m"},
		"unknown provider": {"--new-thread-provider", "pi", "--new-thread-model", "m"},
		"no model":         {"--new-thread-provider", "codex"},
		"model alone":      {"--new-thread-model", "m"},
		"bad permission":   {"--new-thread-provider", "codex", "--new-thread-model", "m", "--new-thread-permission-mode", "plan"},
		"with fallback":    {"--new-thread-provider", "codex", "--new-thread-model", "m", "--fallback", "codex:pool"},
	} {
		if code, _, _ := f.run(t, append(bbInitArgs(f), append([]string{"--dry-run"}, extra...)...), ""); code == 0 {
			t.Errorf("%s accepted", name)
		}
	}
	ran = stubOffer(t, &newThreadOffer{Provider: "codex", Model: "m"})
	if code, _, _ := f.run(t, append(f.args(), "--dry-run", "--detect-takeover"), ""); code != 0 || *ran {
		t.Fatalf("headless: %d detection ran %t", code, *ran)
	}
	if code, _, _ := f.run(t, append(f.args(), "--dry-run", "--new-thread-provider", "claude-code", "--new-thread-model", "m"), ""); code == 0 {
		t.Fatal("headless accepted a takeover")
	}
}

func TestArmCountsOtherFallbacksGainingHandoff(t *testing.T) {
	other := config.Candidate{ID: "other", Agent: config.Agent{Adapter: "codex"}}
	off := other
	off.ID, off.Disabled = "off", true
	nt := config.Candidate{ID: "new-conversation-codex", Agent: config.Agent{Adapter: "bb", BB: &config.BB{NewThread: true}}}
	cfg := &config.Config{FallbackSet: &config.Fallbacks{Candidates: []config.Candidate{other, off, nt}}}
	if n := otherFallbacksGainingHandoff(cfg); n != 1 {
		t.Fatalf("%d", n)
	}
	cfg.Loop.Errors.FailoverOn = []string{"rate_limit"}
	if n := otherFallbacksGainingHandoff(cfg); n != 0 {
		t.Fatalf("already on: %d", n)
	}
	if n := otherFallbacksGainingHandoff(&config.Config{}); n != 0 {
		t.Fatalf("none: %d", n)
	}
}

func TestTakeoverReadiness(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{}
	cfg.Loop.StateDir = dir
	cfg.FallbackSet = &config.Fallbacks{Candidates: []config.Candidate{{ID: "codex-other-pool", Agent: config.Agent{Adapter: "codex", Provider: "codex", Group: "pool-b"}}}}
	now := time.Now()
	if got := takeoverReadiness(cfg, "codex", "codex", now); !strings.Contains(got, "is not known") || !strings.Contains(got, "checked with a probe only when a handoff happens") {
		t.Fatal(got)
	}
	if got := takeoverReadiness(nil, "codex", "codex", now); !strings.Contains(got, "is not known") {
		t.Fatal(got)
	}
	reset := now.Add(5 * time.Hour)
	other := probe.Result{At: now, ErrorClass: "rate_limit", ResetsAt: &reset}
	save := func(r *probe.Result) {
		reg := &health.Registry{Candidates: map[string]*health.Entry{"codex-other-pool": {Last: &other}, "new-conversation-claude-code": {Last: &probe.Result{At: now, OK: true}}}}
		if r != nil {
			reg.Candidates["new-conversation-codex"] = &health.Entry{Last: r}
		}
		if err := reg.Save(dir); err != nil {
			t.Fatal(err)
		}
	}
	save(nil)
	if got := takeoverReadiness(cfg, "codex", "codex", now); !strings.Contains(got, "is not known") {
		t.Fatalf("another quota group's limit was taken for this one: %s", got)
	}
	if got := takeoverReadiness(cfg, "codex", "pool-b", now); !strings.Contains(got, "codex cannot take over now") {
		t.Fatalf("its own group: %s", got)
	}
	save(&probe.Result{At: now.Add(-time.Hour), ErrorClass: "rate_limit", ResetsAt: &reset})
	if got := takeoverReadiness(cfg, "codex", "codex", now); !strings.Contains(got, "codex cannot take over now") || !strings.Contains(got, reset.UTC().Format(time.RFC3339)) || !strings.Contains(got, "(in 5h 0m)") || !strings.Contains(got, "1h 0m ago") {
		t.Fatal(got)
	}
	past := now.Add(-time.Minute)
	save(&probe.Result{At: now.Add(-3 * time.Hour), ErrorClass: "rate_limit", ResetsAt: &past})
	if got := takeoverReadiness(cfg, "codex", "codex", now); !strings.Contains(got, "failed (rate_limit)") || !strings.Contains(got, "3h 0m ago") {
		t.Fatal(got)
	}
	save(&probe.Result{At: now.Add(-50 * time.Hour), OK: true})
	if got := takeoverReadiness(cfg, "codex", "codex", now); !strings.Contains(got, "passed") || !strings.Contains(got, "2d 2h ago") || !strings.Contains(got, "in quota group codex") {
		t.Fatal(got)
	}
}

func TestDetectNewThreadOfferRespectsOverallBudget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	if newThreadDetectBudget != 6*time.Second || newThreadQueryTime != 2500*time.Millisecond {
		t.Fatalf("unexpected defaults: budget=%v query=%v", newThreadDetectBudget, newThreadQueryTime)
	}
	oldBudget, oldQuery := newThreadDetectBudget, newThreadQueryTime
	newThreadDetectBudget = 2 * time.Second
	newThreadQueryTime = 10 * time.Second
	t.Cleanup(func() {
		newThreadDetectBudget = oldBudget
		newThreadQueryTime = oldQuery
	})

	binDir := t.TempDir()
	callsFile := filepath.Join(binDir, "calls")
	for _, tool := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(binDir, tool), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	bbScript := "#!/bin/sh\n" +
		"if [ \"$1\" = --warm ]; then exit 0; fi\n" +
		"printf '%s\\n' \"$*\" >> '" + callsFile + "'\n" +
		"if [ \"$1\" = provider ] && [ \"$2\" = list ]; then\n" +
		"  printf '%s' '[{\"id\":\"claude-code\",\"available\":true},{\"id\":\"codex\",\"available\":true}]'\n" +
		"  exit 0\n" +
		"fi\n" +
		"exec sleep 30\n"
	if err := os.WriteFile(filepath.Join(binDir, "bb"), []byte(bbScript), 0o700); err != nil {
		t.Fatal(err)
	}

	for _, tool := range []string{"bb", "claude", "codex"} {
		warm := exec.Command(filepath.Join(binDir, tool), "--warm")
		if out, err := warm.CombinedOutput(); err != nil {
			t.Fatalf("warm %s: %v %s", tool, err, out)
		}
	}

	lookPath := func(name string) (string, error) {
		p := filepath.Join(binDir, name)
		if _, err := os.Stat(p); err != nil {
			return "", err
		}
		return p, nil
	}

	start := time.Now()
	offer := detectNewThreadOffer(context.Background(), "acp-antigravity", lookPath)
	elapsed := time.Since(start)
	if offer != nil {
		t.Fatalf("expected nil offer on stalled bb, got %+v", offer)
	}
	if elapsed >= 6*time.Second {
		t.Fatalf("detectNewThreadOffer exceeded overall budget: %v", elapsed)
	}
	rawCalls, err := os.ReadFile(callsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawCalls), "provider list --json") || !strings.Contains(string(rawCalls), "provider models claude-code --json") {
		t.Fatalf("expected provider list and claude-code query, got:\n%s", rawCalls)
	}
}
