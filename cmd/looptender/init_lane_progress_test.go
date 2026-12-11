package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestInitLaneProgressIsOptInAndCarriedBySuccessors(t *testing.T) {
	for _, c := range []struct {
		name       string
		first      []string
		next       []string
		firstLanes bool
		nextLanes  bool
	}{
		{"default off, successor off", nil, nil, false, false},
		{"opted in, successor carries it", []string{"--lane-progress"}, nil, true, true},
		{"off, successor opts in", nil, []string{"--lane-progress"}, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newSetupFixture(t)
			code, out, errOut := f.run(t, append(f.args(), c.first...), "")
			if code != 0 {
				t.Fatal(errOut)
			}
			pred := filepath.Join(f.destination, config.FileName)
			cfg, err := config.Load(pred)
			if err != nil || cfg.Loop.Progress.Lanes != c.firstLanes {
				t.Fatalf("first: %+v %v", cfg.Loop.Progress, err)
			}
			raw, _ := os.ReadFile(pred)
			if strings.Contains(string(raw), "lanes:") != c.firstLanes || strings.Contains(out, "Lane progress: on") != c.firstLanes {
				t.Fatalf("key written %t, line printed %t, want %t", strings.Contains(string(raw), "lanes:"), strings.Contains(out, "Lane progress: on"), c.firstLanes)
			}
			dest := filepath.Join(f.root, "private", "example-next")
			args := append([]string{"--non-interactive", "--name", "example-next", "--agent", "codex", "--project", f.project, "--directory", dest, "--task", "Continue the fictional example task.", "--succeeds", pred}, c.next...)
			if code, _, errOut := f.run(t, args, ""); code != 0 {
				t.Fatal(errOut)
			}
			next, err := config.Load(filepath.Join(dest, config.FileName))
			if err != nil || next.Loop.Progress.Lanes != c.nextLanes {
				t.Fatalf("successor: %+v %v", next.Loop.Progress, err)
			}
		})
	}
}
