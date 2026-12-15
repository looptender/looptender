package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/nativelane"
)

func TestLaneRouteFoldersAdviceOnlyWithoutTheOptIn(t *testing.T) {
	for _, c := range []struct {
		name    string
		optIn   bool
		addDir  bool
		enabled bool
		want    bool
	}{
		{"not opted in", false, true, true, true},
		{"opted in", true, true, true, false},
		{"no --add-dir on the route", false, false, true, false},
		{"lanes not enabled", false, true, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newDoctorFixture(t)
			extra := []string{"--allowedTools", "Bash(git:*)"}
			if c.addDir {
				extra = append(extra, "--add-dir", "/example/notes")
			}
			f.loop["adapter"], f.loop["provider"] = "claude", "claude-code"
			delete(f.loop, "bb")
			f.loop["claude"] = map[string]any{"cli": f.executable, "workdir": f.root, "extra_args": extra}
			if c.optIn {
				f.loop["lanes_own_folders_only"] = true
			}
			f.save(t)
			if c.enabled {
				if err := nativelane.Enable(f.state, 1, 2, "claude-code"); err != nil {
					t.Fatal(err)
				}
			}
			_, vout, verr := runValidate(t, f)
			var dout, derr bytes.Buffer
			run(context.Background(), []string{"doctor", "-c", f.config, "--offline"}, &dout, &derr)
			for name, text := range map[string]string{"validate": vout + verr, "doctor": dout.String() + derr.String()} {
				lines := 0
				for _, line := range strings.Split(text, "\n") {
					if strings.Contains(line, "still inherit the --add-dir folders") {
						lines++
						if !strings.Contains(line+text, "lanes_own_folders_only: true") {
							t.Fatalf("%s gives no opt-in: %s", name, text)
						}
					}
				}
				if (lines == 1) != c.want || lines > 1 {
					t.Fatalf("%s printed the line %d times, want %t:\n%s", name, lines, c.want, text)
				}
			}
		})
	}
}
