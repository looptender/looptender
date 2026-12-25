package scenario

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/state"
)

func TestFaultDamagedUsageLimit(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"empty", "truncated", "garbage"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			w := laneLoop(t, 2)
			if err := state.SaveUsageLimit(w.runtimeDir(), &state.UsageLimit{Target: laneRoute, Provider: "codex", ResetsAt: w.Now.Add(48 * time.Hour), ObservedAt: w.Now}); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(w.runtimeDir(), state.UsageLimitFileName)
			good, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			damaged := recordDamage[how](good)
			if err := os.WriteFile(path, damaged, 0o600); err != nil {
				t.Fatal(err)
			}
			unchanged := func(s *Step, after string) {
				t.Helper()
				now, err := os.ReadFile(path)
				w.Check(s, "the damaged record is unchanged after "+after, check(err == nil && bytes.Equal(now, damaged), "%s was rewritten or removed: %v", state.UsageLimitFileName, err))
			}
			w.Thread(primaryThread).FinishTurn()
			w.requestLane("docs")

			w.Advance(time.Hour)
			s := w.Tick()
			w.Check(s, "the check starts no lane, refuses the request and names the record", all(exit(s, 0), holds(s),
				check(w.laneTurns("docs") == 0 && w.laneState("docs") == "not recorded", "docs is %s after %d turns", w.laneState("docs"), w.laneTurns("docs")),
				check(!fileExists(w.requestPath("docs")), "the request is still pending"),
				check(strings.Contains(warningsOf(s), "lane request docs refused, nothing started") && strings.Contains(warningsOf(s), state.UsageLimitFileName), "warnings %s", warningsOf(s))))
			unchanged(s, "a check with a lane request")

			w.Advance(time.Hour)
			s = w.Tick()
			w.Check(s, "the next check still wakes the idle session on its own route", all(exit(s, 0), action(s, "wake"), holds(s),
				check(s.Tick["target"] == "primary", "target %v", s.Tick["target"])))
			unchanged(s, "a wake")

			st := w.Run("status", "-c", w.Config)
			w.Check(s, "status works, names the record and claims no limit", check(st.Code == 0 && strings.Contains(st.Stdout, state.UsageLimitFileName+" cannot be read") && !strings.Contains(st.Stdout, "resets 20"), "status: exit %d\n%s%s", st.Code, st.Stdout, st.Stderr))
			s = w.Control("pause")
			w.Check(s, "pause works", all(exit(s, 0), holds(s, "paused")))
			unchanged(s, "status and pause")

			away := t.TempDir()
			_, steps, _ := strings.Cut(st.Stdout, "Move ")
			steps, _, printed := strings.Cut(steps, " out of the state directory")
			if !printed {
				t.Fatalf("status prints no step to take: %s", st.Stdout)
			}
			steps = strings.ReplaceAll(steps, "the file", state.UsageLimitFileName)
			moved := 0
			for _, name := range strings.Fields(steps) {
				if !strings.HasPrefix(name, state.UsageLimitFileName) {
					continue
				}
				if err := os.Rename(filepath.Join(w.runtimeDir(), name), filepath.Join(away, name)); err != nil {
					t.Fatal(err)
				}
				moved++
			}
			if moved == 0 {
				t.Fatalf("status names no file to move: %s", steps)
			}
			w.Control("resume")
			w.requestLane("notes")
			w.Advance(time.Minute)
			s = w.Tick()
			w.laneTurnEnds("notes")
			w.standinsEnd()
			w.Check(s, "once a person does what status says a new request starts once", all(exit(s, 0),
				check(w.laneTurns("notes") == 1 && w.laneTurns("docs") == 0, "notes ran %d turns, docs %d", w.laneTurns("notes"), w.laneTurns("docs"))))
		})
	}
}
