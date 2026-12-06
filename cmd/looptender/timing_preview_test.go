//go:build unix

package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/allowance"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
)

// treeOf is every file under dir with its mode, time and contents' digest.
func treeOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, _ := d.Info()
		sum := ""
		if !d.IsDir() {
			b, _ := os.ReadFile(p)
			sum = fmt.Sprintf("%x", sha256.Sum256(b))
		}
		out[p] = fmt.Sprintf("%v %v %s", info.Mode(), info.ModTime().UnixNano(), sum)
		return nil
	})
	return out
}

// The preview runs before timing is turned on, from the recorded readings
// alone: it runs no probe or other command and writes nothing, says what
// timing would have done, and says "can't tell" with the reason when no
// reading is recorded.
func TestTimingPreviewCommand(t *testing.T) {
	f := newFixture(t)
	original, _ := os.ReadFile(f.cfg)
	write(t, f.cfg, string(original)+"  timing:\n    enabled: false\n    windows: [seven_day]\n    steps: [primary, example-large]\n", 0o600)
	// Any command the preview started would leave this marker.
	marker := filepath.Join(f.dir, "ran")
	for _, name := range []string{"bb", "claude", "codex"} {
		write(t, filepath.Join(f.dir, "bin", name), "#!/bin/sh\necho \"$0\" >> '"+marker+"'\nexit 1\n", 0o700)
	}
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	unchanged := func(step string, before map[string]string) {
		t.Helper()
		if _, err := os.Stat(marker); err == nil {
			b, _ := os.ReadFile(marker)
			t.Fatalf("%s ran a command: %s", step, b)
		}
		after := treeOf(t, f.dir)
		for p, v := range before {
			if after[p] != v {
				t.Errorf("%s changed %s", step, p)
			}
		}
		for p := range after {
			if _, ok := before[p]; !ok {
				t.Errorf("%s wrote %s", step, p)
			}
		}
	}

	before := treeOf(t, f.dir)
	code, out, errs := f.run("timing", "preview")
	if code != exitOK || out != "timing preview: can't tell: no reading of a named window of the first route's account is recorded\n" {
		t.Fatalf("no readings: %d %q %q", code, out, errs)
	}
	unchanged("a preview with no readings", before)

	// Fictional readings: the seven-day window resets in 2 h, read at 60%
	// used 30 min ago, so with timing on it would have stepped up then.
	now := time.Now().UTC()
	resets := now.Add(2 * time.Hour)
	id := probe.UsageIdentity(cfg.Loop.PrimaryCandidate())
	reading := func(ago time.Duration, used float64) *probe.Usage {
		return &probe.Usage{At: now.Add(-ago), Source: probe.UsageSourceClaude, Identity: id,
			Windows: []probe.UsageWindow{{Key: "seven_day", Used: used, ResetsAt: &resets}}}
	}
	hist := allowance.Add(allowance.Add(nil, reading(30*time.Hour, 0.30)), reading(30*time.Minute, 0.60))
	reg := &health.Registry{Candidates: map[string]*health.Entry{"primary": {Usage: reading(30*time.Minute, 0.60), UsageHistory: hist}}}
	if err := reg.Save(cfg.Loop.StateDir); err != nil {
		t.Fatal(err)
	}

	before = treeOf(t, f.dir)
	code, out, errs = f.run("timing", "preview")
	if code != exitOK || !strings.Contains(out, "as if timing had been on from ") ||
		!strings.Contains(out, ": step up to example-large: the seven_day allowance resets in 2h 30m with 40% unused (reading 0m old); still on it now\n") {
		t.Fatalf("preview: %d %q %q", code, out, errs)
	}
	code, out, errs = f.run("timing", "preview", "--json")
	var got timingPreviewOut
	if err := json.Unmarshal([]byte(out), &got); code != exitOK || err != nil {
		t.Fatalf("json: %d %v %q %q", code, err, out, errs)
	}
	if len(got.Moves) != 1 || got.Moves[0].Action != "up" || got.Moves[0].To != "example-large" || got.Moves[0].Rule != "step_up" ||
		got.Moves[0].Reason != "near_reset_unused" || got.End != "example-large" || got.Now == nil || got.CantTell != "" {
		t.Fatalf("json: %s", out)
	}
	// A day back leaves out the reading 30 h ago; the move is the same.
	if code, out, _ = f.run("timing", "preview", "--since", "24h"); code != exitOK || !strings.Contains(out, "step up to example-large") {
		t.Fatalf("since: %d %q", code, out)
	}
	unchanged("a preview with readings", before)

	if code, _, errs = f.run("timing", "preview", "--since", "-1h"); code != exitUsage {
		t.Fatalf("negative since: %d %q", code, errs)
	}
	if code, _, _ = f.run("timing", "apply"); code != exitUsage {
		t.Fatalf("an unknown subcommand: %d", code)
	}
}
