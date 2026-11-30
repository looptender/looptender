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

	"github.com/looptender/looptender/internal/config"
)

func setupCommand(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestSetupIdleSpacingValues(t *testing.T) {
	for _, c := range []struct {
		name               string
		declined, observed bool
		written            bool
		reason, text       string
	}{
		{"a woken target", false, false, true, "", setupIdleSpacingOn},
		{"declined with the flag", true, false, false, "declined", setupIdleSpacingOff},
		{"an observed session", false, true, false, "observed_session", setupIdleSpacingObserved},
		{"an observed session, flag given too", true, true, false, "observed_session", setupIdleSpacingObserved},
	} {
		t.Run(c.name, func(t *testing.T) {
			key, r := setupIdleSpacing(c.declined, c.observed)
			if (key != nil) != c.written || r.Written != c.written || r.Reason != c.reason || r.Text != c.text {
				t.Fatalf("key %+v report %+v", key, r)
			}
			if c.written && (key.First.Duration != 10*time.Minute || key.Max.Duration != 50*time.Minute || key.HoldAfter != 0 || r.First != "10m0s" || r.Max != "50m0s") {
				t.Fatalf("values: %+v %+v", key, r)
			}
			if !c.written && (r.First != "" || r.Max != "") {
				t.Fatalf("values reported with no key: %+v", r)
			}
		})
	}
	// What the person is told with the key: the cap, why, and that the
	// saving is unmeasured; and how to leave it out.
	for _, want := range []string{"first 10m0s, max 50m0s", "assumed one-hour prompt-cache lifetime", "the saving is unmeasured", "--no-idle-spacing"} {
		if !strings.Contains(setupIdleSpacingOn, want) {
			t.Errorf("the plan line lacks %q", want)
		}
	}
	for _, want := range []string{"50m cap", "assumed one-hour prompt-cache lifetime", "the saving is unmeasured", "`idle_spacing: {}` means first 10m, max 2h"} {
		if !strings.Contains(setupIdleSpacingComment, want) {
			t.Errorf("the file comment lacks %q", want)
		}
	}
}

// A new setup writes progress.idle_spacing at first 10m, max 50m, with no
// hold, says so in the plan before anything is written, and the written
// configuration validates and reads back as spaced. Non-interactive and
// interactive setups write the same.
func TestInitWritesIdleSpacingForANewLoop(t *testing.T) {
	for _, mode := range []string{"non-interactive", "interactive"} {
		t.Run(mode, func(t *testing.T) {
			f := newSetupFixture(t)
			args, input := f.args(), ""
			if mode == "interactive" {
				args, input = args[1:], strings.Repeat("\n", 60) // every question answered with its default
			}
			// The dry-run plan shows the line and writes nothing.
			code, out, errOut := f.run(t, append(append([]string{}, args...), "--dry-run"), input)
			if code != 0 || !strings.Contains(out, setupIdleSpacingOn+"\n") || !strings.Contains(out, "Dry run: no files written.") {
				t.Fatalf("dry run %d: %s %s", code, out, errOut)
			}
			if _, err := os.Stat(f.destination); !os.IsNotExist(err) {
				t.Fatalf("dry run wrote files: %v", err)
			}
			code, out, errOut = f.run(t, args, input)
			if code != 0 || !strings.Contains(out, setupIdleSpacingOn+"\n") {
				t.Fatalf("%d: %s %s", code, out, errOut)
			}
			path := filepath.Join(f.destination, config.FileName)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(string(raw), setupIdleSpacingComment) || strings.Contains(string(raw), "hold_after") {
				t.Fatalf("file:\n%s", raw)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			first, max := cfg.Loop.Progress.IdleSpacingWaits()
			if first != 10*time.Minute || max != 50*time.Minute || cfg.Loop.Progress.IdleSpacingHoldAfter() != 0 {
				t.Fatalf("idle spacing %v %v hold %d", first, max, cfg.Loop.Progress.IdleSpacingHoldAfter())
			}
			if code, _, errs := setupCommand(t, "validate", "-c", path); code != exitOK {
				t.Fatalf("validate: %d %s", code, errs)
			}
			if code, out, errs := setupCommand(t, "status", "-c", path); code != exitOK || !strings.Contains(out, "idle spacing: on (first 10m0s, max 50m0s); 0 idle wake(s) spaced on record") {
				t.Fatalf("status: %d %s %s", code, out, errs)
			}
		})
	}
}

// --no-idle-spacing leaves the key and the comment out, and says so. The
// loop then behaves as every loop did before: no spacing.
func TestInitLeavesIdleSpacingOutWhenDeclined(t *testing.T) {
	f := newSetupFixture(t)
	code, out, errOut := f.run(t, append(f.args(), "--no-idle-spacing"), "")
	if code != 0 || !strings.Contains(out, setupIdleSpacingOff+"\n") || strings.Contains(out, "first 10m0s") {
		t.Fatalf("%d: %s %s", code, out, errOut)
	}
	path := filepath.Join(f.destination, config.FileName)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "idle_spacing") || strings.HasPrefix(string(raw), "#") {
		t.Fatalf("file:\n%s", raw)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if first, max := cfg.Loop.Progress.IdleSpacingWaits(); first != 0 || max != 0 || cfg.Loop.Progress.IdleSpacing != nil {
		t.Fatalf("spacing on: %v %v", first, max)
	}
	if code, out, _ := setupCommand(t, "status", "-c", path); code != exitOK || strings.Contains(out, "idle spacing: on") {
		t.Fatalf("status: %s", out)
	}
}

// The JSON a client reads: what was written, or why not, in the preview and
// after creation.
func TestInitJSONReportsIdleSpacing(t *testing.T) {
	for _, c := range []struct {
		name   string
		extra  []string
		want   initIdleSpacing
		inFile bool
	}{
		{"written", nil, initIdleSpacing{Written: true, First: "10m0s", Max: "50m0s", Text: setupIdleSpacingOn}, true},
		{"declined", []string{"--no-idle-spacing"}, initIdleSpacing{Reason: "declined", Text: setupIdleSpacingOff}, false},
	} {
		for _, dry := range []bool{true, false} {
			f := newSetupFixture(t)
			args := append(append(f.args(), "--json"), c.extra...)
			if dry {
				args = append(args, "--dry-run")
			}
			code, out, errOut := f.run(t, args, "")
			var r struct {
				Outcome     string          `json:"outcome"`
				IdleSpacing initIdleSpacing `json:"idleSpacing"`
			}
			if err := json.Unmarshal([]byte(out), &r); err != nil || code != 0 {
				t.Fatalf("%s dry=%v: %d %s %s", c.name, dry, code, out, errOut)
			}
			if r.IdleSpacing != c.want {
				t.Fatalf("%s dry=%v: %+v", c.name, dry, r.IdleSpacing)
			}
			raw, err := os.ReadFile(filepath.Join(f.destination, config.FileName))
			if dry != (err != nil) || (!dry && strings.Contains(string(raw), "idle_spacing") != c.inFile) {
				t.Fatalf("%s dry=%v: file %q %v", c.name, dry, raw, err)
			}
		}
	}
}

// A session looptender only observes is sent nothing, so there is no idle
// wake to space: the key is left out and the reason is stated, with or
// without the flag.
func TestInitLeavesIdleSpacingOutForAnObservedSession(t *testing.T) {
	for _, extra := range [][]string{nil, {"--no-idle-spacing"}} {
		dir := filepath.Join(t.TempDir(), "setup")
		var out, errOut bytes.Buffer
		e := env{ctx: context.Background(), stdout: &out, stderr: &errOut}
		args := append([]string{"--non-interactive", "--agent", "sessionpipe", "--name", "observed-example", "--session", spSession, "--directory", dir}, extra...)
		if code := setupLoop(e, args, strings.NewReader(""), noCLI); code != exitOK {
			t.Fatalf("exit %d: %s", code, errOut.String())
		}
		raw, err := os.ReadFile(filepath.Join(dir, config.FileName))
		if err != nil || strings.Contains(string(raw), "idle_spacing") || !strings.Contains(out.String(), setupIdleSpacingObserved+"\n") {
			t.Fatalf("file %q %v\n%s", raw, err, out.String())
		}
		dir = filepath.Join(t.TempDir(), "setup")
		out.Reset()
		args = append([]string{"--non-interactive", "--json", "--dry-run", "--agent", "sessionpipe", "--name", "observed-example", "--session", spSession, "--directory", dir}, extra...)
		if code := setupLoop(e, args, strings.NewReader(""), noCLI); code != exitOK {
			t.Fatalf("exit %d: %s", code, errOut.String())
		}
		var r struct {
			IdleSpacing initIdleSpacing `json:"idleSpacing"`
		}
		if err := json.Unmarshal(out.Bytes(), &r); err != nil || r.IdleSpacing != (initIdleSpacing{Reason: "observed_session", Text: setupIdleSpacingObserved}) {
			t.Fatalf("%+v %v", r.IdleSpacing, err)
		}
	}
}

// The key's own defaults are not setup's values: idle_spacing: {} is still
// first 10m, max 2h, and a configuration without the key is still off.
func TestSetupIdleSpacingDoesNotChangeTheKeysDefaults(t *testing.T) {
	if config.DefaultIdleSpacingFirst != 10*time.Minute || config.DefaultIdleSpacingMax != 2*time.Hour {
		t.Fatalf("defaults moved: %v %v", config.DefaultIdleSpacingFirst, config.DefaultIdleSpacingMax)
	}
	if setupIdleSpacingMax >= time.Hour || setupIdleSpacingFirst != config.DefaultIdleSpacingFirst {
		t.Fatalf("setup values: %v %v", setupIdleSpacingFirst, setupIdleSpacingMax)
	}
}

// Every kind of target init wakes gets the key at setup's values and no
// hold, and none of them gets it with --no-idle-spacing: headless Claude
// Code, Codex, Cursor and Antigravity, a BB thread, and a BB thread with a
// takeover into a new conversation. Each written file validates.
func TestInitWritesIdleSpacingForEveryWokenTargetKind(t *testing.T) {
	for _, c := range []struct {
		name    string
		adapter string
		args    func(f setupFixture) []string
	}{
		{"headless Codex", "codex", func(f setupFixture) []string { return f.args() }},
		{"headless Claude Code", "claude", func(f setupFixture) []string { return append(f.args(), "--agent", "claude") }},
		{"headless Cursor", "cursor", func(f setupFixture) []string {
			return append(f.args(), "--agent", "cursor", "--model", "example-model")
		}},
		{"headless Antigravity", "antigravity", func(f setupFixture) []string { return append(f.args(), "--agent", "antigravity") }},
		{"a BB thread", "bb", func(f setupFixture) []string {
			return append(f.args(), "--agent", "bb", "--thread", "thr_example", "--provider", "codex")
		}},
		{"a BB thread with a new-conversation takeover", "bb", func(f setupFixture) []string {
			return append(bbInitArgs(f), "--new-thread-provider", "codex", "--new-thread-model", "example-model")
		}},
	} {
		for _, declined := range []bool{false, true} {
			name := c.name
			if declined {
				name += ", declined"
			}
			t.Run(name, func(t *testing.T) {
				f := newSetupFixture(t)
				args := c.args(f)
				if declined {
					args = append(args, "--no-idle-spacing")
				}
				code, out, errOut := f.run(t, args, "")
				if code != 0 {
					t.Fatalf("%d: %s %s", code, out, errOut)
				}
				path := filepath.Join(f.destination, config.FileName)
				cfg, err := config.Load(path)
				if err != nil {
					t.Fatal(err)
				}
				if cfg.Loop.Adapter != c.adapter {
					t.Fatalf("adapter %s, want %s", cfg.Loop.Adapter, c.adapter)
				}
				first, max := cfg.Loop.Progress.IdleSpacingWaits()
				raw, _ := os.ReadFile(path)
				if declined {
					if cfg.Loop.Progress.IdleSpacing != nil || strings.Contains(string(raw), "idle_spacing") || !strings.Contains(out, setupIdleSpacingOff+"\n") {
						t.Fatalf("key written when declined:\n%s", raw)
					}
				} else if first != 10*time.Minute || max != 50*time.Minute || cfg.Loop.Progress.IdleSpacingHoldAfter() != 0 ||
					!strings.HasPrefix(string(raw), setupIdleSpacingComment) || !strings.Contains(out, setupIdleSpacingOn+"\n") {
					t.Fatalf("idle spacing %v %v hold %d:\n%s", first, max, cfg.Loop.Progress.IdleSpacingHoldAfter(), raw)
				}
				if code, _, errs := setupCommand(t, "validate", "-c", path); code != exitOK {
					t.Fatalf("validate: %d %s", code, errs)
				}
			})
		}
	}
}
