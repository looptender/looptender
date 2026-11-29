//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

func TestGoalCLIWholeLargeInputAndHistory(t *testing.T) {
	f := newFixture(t)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	refs := make([]string, 32)
	for i := range refs {
		refs[i] = strings.Repeat("x", 2048)
	}
	spec := control.GoalSpec{Title: "fictional-large-goal", ObjectiveRefs: refs, AcceptanceRefs: refs, ScopeRefs: refs, AuthorizationRefs: refs, EvidenceRefs: refs, NextAction: &control.GoalNextAction{Summary: "Verify fictional acceptance", Refs: refs}}
	input := filepath.Join(t.TempDir(), "goal-input.json")
	b, _ := json.MarshalIndent(spec, "", "  ")
	if len(b) <= 32768 {
		t.Fatal("fixture did not cross old bound")
	}
	write(t, input, string(b), 0600)
	if c, _, e := f.run("goal", "create", "--file", input); c != exitOK {
		t.Fatal(e)
	}
	g, err := control.LoadGoal(cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	id := g.ID
	if !reflect.DeepEqual(g.Revisions[0].Spec, spec) {
		t.Fatal("create lost fields")
	}
	spec.Title = "fictional-revised-goal"
	b, _ = json.MarshalIndent(spec, "", "  ")
	write(t, input, string(b), 0600)
	if c, _, e := f.run("goal", "revise", "--id", id, "--revision", "1", "--file", input); c != exitOK {
		t.Fatal(e)
	}
	g, err = control.LoadGoal(cfg.Loop.StateDir)
	if err != nil || g.ID != id || len(g.Revisions) != 2 || !reflect.DeepEqual(g.Revisions[1].Spec, spec) || g.Revisions[0].Spec.Title != "fictional-large-goal" {
		t.Fatal("revision lost identity/history/fields", err)
	}
	before, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, control.GoalName))
	// A third full revision exceeds the unchanged 1 MiB history cap.
	if c, _, e := f.run("goal", "revise", "--id", id, "--revision", "2", "--file", input); c == exitOK || !strings.Contains(e, "history exceeds maximum size") {
		t.Fatal("store cap changed", e)
	}
	after, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, control.GoalName))
	if !bytes.Equal(before, after) {
		t.Fatal("full history modified")
	}
	if f.read("calls") != "" || f.read("probes") != "" {
		t.Fatal("metadata called provider")
	}
}

func TestGoalCLIInputByteBoundary(t *testing.T) {
	f := newFixture(t)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(t.TempDir(), "goal-input.json")
	small := []byte(`{"title":"fictional-private-marker","objectiveRefs":["x"],"acceptanceRefs":["y"]}`)
	exact := append(small, bytes.Repeat([]byte(" "), (3<<20)-len(small))...)
	overflow := append(append([]byte(nil), exact...), ' ')
	write(t, input, string(overflow), 0600)
	if c, out, e := f.run("goal", "create", "--file", input); c != exitUsage || !strings.Contains(e, "goal input exceeds maximum size (3 MiB)") || strings.Contains(out+e, "fictional-private-marker") {
		t.Fatal("overflow accepted/misreported", c, e)
	}
	if _, err := os.Stat(filepath.Join(cfg.Loop.StateDir, control.GoalName)); !os.IsNotExist(err) {
		t.Fatal("overflow created goal")
	}
	write(t, input, string(exact), 0600)
	if c, _, e := f.run("goal", "create", "--file", input); c != exitOK {
		t.Fatal("exact boundary", e)
	}
	g, _ := control.LoadGoal(cfg.Loop.StateDir)
	if c, _, e := f.run("goal", "revise", "--id", g.ID, "--revision", "1", "--file", input); c != exitOK {
		t.Fatal("exact revise boundary", e)
	}
	before, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, control.GoalName))
	write(t, input, string(overflow), 0600)
	if c, _, e := f.run("goal", "revise", "--id", g.ID, "--revision", "2", "--file", input); c != exitUsage || !strings.Contains(e, "goal input exceeds maximum size (3 MiB)") {
		t.Fatal("overflow revise", e)
	}
	after, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, control.GoalName))
	if !bytes.Equal(before, after) {
		t.Fatal("overflow changed history")
	}
	saved, _ := os.ReadFile(input)
	if !bytes.Equal(saved, overflow) {
		t.Fatal("input truncated")
	}
	if f.read("calls") != "" || f.read("probes") != "" {
		t.Fatal("metadata called provider")
	}
}

func TestGoalCLIInputDecoderCompatibility(t *testing.T) {
	for name, data := range map[string]string{
		"malformed":               `{"title":"fictional-private-marker"`,
		"unknown":                 `{"title":"fictional-private-marker","objectiveRefs":["x"],"acceptanceRefs":["y"],"extra":true}`,
		"duplicate final invalid": `{"title":"fictional-private-marker","title":"","objectiveRefs":["x"],"acceptanceRefs":["y"]}`,
		"duplicate final valid":   `{"title":"first","title":"fictional-private-marker","objectiveRefs":["x"],"acceptanceRefs":["y"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			cfg, err := config.Load(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			input := filepath.Join(t.TempDir(), "goal-input.json")
			write(t, input, data, 0600)
			c, out, e := f.run("goal", "create", "--file", input)
			if strings.Contains(out+e, "fictional-private-marker") {
				t.Fatal("input echoed")
			}
			if name == "duplicate final valid" {
				if c != exitOK {
					t.Fatal(e)
				}
				g, err := control.LoadGoal(cfg.Loop.StateDir)
				if err != nil || g.Revisions[0].Spec.Title != "fictional-private-marker" {
					t.Fatal("duplicate decoding changed", err)
				}
			} else {
				if c != exitUsage {
					t.Fatal("malformed input accepted", c)
				}
				if _, err := os.Stat(filepath.Join(cfg.Loop.StateDir, control.GoalName)); !os.IsNotExist(err) {
					t.Fatal("invalid input created goal")
				}
			}
			if f.read("calls") != "" || f.read("probes") != "" {
				t.Fatal("metadata called provider")
			}
		})
	}
}
