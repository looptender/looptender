package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestInitLaneSlotsIsOptInAndCarriedBySuccessors(t *testing.T) {
	for _, c := range []struct {
		name        string
		first, next []string
		want, then  int
	}{
		{"default off", nil, nil, 0, 0},
		{"carried", []string{"--lane-slots", "4"}, nil, 4, 4},
		{"changed by the successor", []string{"--lane-slots", "4"}, []string{"--lane-slots", "2"}, 4, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newSetupFixture(t)
			code, out, errOut := f.run(t, append(f.args(), c.first...), "")
			if code != 0 {
				t.Fatal(errOut)
			}
			pred := filepath.Join(f.destination, config.FileName)
			cfg, err := config.Load(pred)
			if err != nil || cfg.Loop.Progress.LaneSlots != c.want || strings.Contains(out, "Lane slots: ") != (c.want > 0) {
				t.Fatalf("first: %+v %v %s", cfg.Loop.Progress, err, out)
			}
			dest := filepath.Join(f.root, "private", "example-next")
			args := append([]string{"--non-interactive", "--name", "example-next", "--agent", "codex", "--project", f.project, "--directory", dest, "--task", "Continue the fictional example task.", "--succeeds", pred}, c.next...)
			if code, _, errOut := f.run(t, args, ""); code != 0 {
				t.Fatal(errOut)
			}
			next, err := config.Load(filepath.Join(dest, config.FileName))
			if err != nil || next.Loop.Progress.LaneSlots != c.then {
				t.Fatalf("successor: %+v %v", next.Loop.Progress, err)
			}
		})
	}
	f := newSetupFixture(t)
	if code, _, errOut := f.run(t, append(f.args(), "--lane-slots", "1"), ""); code == 0 || !strings.Contains(errOut, "--lane-slots must be from 2 to 50") {
		t.Fatalf("out of range: %d %s", code, errOut)
	}
}
