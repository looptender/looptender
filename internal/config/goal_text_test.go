package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoalTextFile(t *testing.T) {
	dir := t.TempDir()
	load := func(extra string) (*Config, error) {
		path := filepath.Join(dir, "looptender.yaml")
		if err := os.WriteFile(path, []byte(valid+extra), 0o600); err != nil {
			t.Fatal(err)
		}
		return Load(path)
	}
	cfg, err := load("  prompt_goal: true\n  goal_text_file: state/goal.md\n")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(cfg.Loop.StateDir, "goal.md"); cfg.Loop.GoalTextFile != want {
		t.Fatalf("resolved to %q, want %q", cfg.Loop.GoalTextFile, want)
	}
	if cfg, err := load(""); err != nil || cfg.Loop.GoalTextFile != "" {
		t.Fatalf("without the key: %v", err)
	}
	for _, c := range []struct{ name, extra, want string }{
		{"without prompt_goal", "  goal_text_file: state/goal.md\n", "goal_text_file needs loop.prompt_goal"},
		{"outside the state folder", "  prompt_goal: true\n  goal_text_file: goal.md\n", "must be goal.md in the loop's own state folder"},
		{"another name", "  prompt_goal: true\n  goal_text_file: state/other.md\n", "must be goal.md in the loop's own state folder"},
		{"a folder below", "  prompt_goal: true\n  goal_text_file: state/sub/goal.md\n", "must be goal.md in the loop's own state folder"},
		{"climbing out", "  prompt_goal: true\n  goal_text_file: state/../../goal.md\n", "must be goal.md in the loop's own state folder"},
	} {
		if _, err := load(c.extra); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}
