package scenario

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const awayLineTail = " extras=- record=away/state.json]\n"

func (w *World) awayDir() string {
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(w.home, "Library", "Application Support", "looptender", "away")
	case "windows":
		return filepath.Join(w.home, "AppData", "Local", "looptender", "away")
	}
	return filepath.Join(w.home, ".local", "state", "looptender", "away")
}

func (w *World) GoAway(scope string) {
	w.t.Helper()
	since := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	body := fmt.Sprintf(`{"version":1,"id":"aw-7f3c","scope":[%q],"level":"routine","since":%q,"ceiling":%q,"by":{"kind":"person","check":"session"},"changedAt":%q,"generation":1}`,
		scope, since.Format(time.RFC3339), since.Add(24*time.Hour).Format(time.RFC3339), since.Format(time.RFC3339))
	if err := os.MkdirAll(w.awayDir(), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.awayDir(), "state.json"), []byte(body), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func awayLineCount(s *Step, want int) error {
	if len(s.Sent) != 1 {
		return fmt.Errorf("sent %s, want one send", describeSends(s.Sent))
	}
	m := s.Sent[0].Message
	if n := strings.Count(m, "\n[looptender:away id=aw-7f3c level=routine until="); n != want || strings.Count(m, awayLineTail) != want {
		return fmt.Errorf("%d away lines, want %d, in %q", n, want, m)
	}
	return nil
}

func TestScenarioAwayLineByAdapter(t *testing.T) {
	t.Parallel()
	for name, setup := range map[string]func(w *World){
		"bb":     func(w *World) { w.Init() },
		"claude": func(w *World) { w.InitHeadless("claude") },
		"codex":  func(w *World) { w.InitHeadless("codex") },
		"defined": func(w *World) {
			w.Headless = "example-agent"
			dir := filepath.Join(w.Root, "setup")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			w.Config = filepath.Join(dir, "keepgoing.yaml")
			if err := os.WriteFile(w.Config, []byte(fmt.Sprintf(definedAgentConfig, w.BinPath("example-agent"), w.Project, scenarioTask)), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := NewWorld(t, scenarioStart)
			setup(w)
			w.Control("enable")
			w.GoAway("loop:example-loop")
			w.Advance(time.Minute)
			s := w.Tick()
			w.Check(s, "the wake carries the away line", all(action(s, "wake"), awayLineCount(s, 1)))
			if err := os.WriteFile(filepath.Join(w.awayDir(), "state.json"), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			w.Commit("feat: fictional first step")
			if name == "bb" {
				w.Thread(primaryThread).FinishTurn()
			}
			w.Advance(5 * time.Minute)
			s = w.Tick()
			w.Check(s, "no line with an unreadable record", all(action(s, "wake"), awayLineCount(s, 0)))
		})
	}
}

func TestScenarioAwayLineInAHandoffBrief(t *testing.T) {
	t.Parallel()
	w := NewWorld(t, scenarioStart)
	limitLoop(w, existingFallback)
	primary := w.Thread(primaryThread)
	w.Thread(altThread)
	w.Control("enable")
	w.Advance(time.Minute)
	w.Tick()
	w.GoAway("loop:example-loop")
	w.Advance(9 * time.Minute)
	primary.RateLimited(w.Now.Add(5 * time.Hour))
	w.Advance(time.Minute)
	s := w.Tick()
	w.Check(s, "the brief carries the away line", all(action(s, "handoff"), awayLineCount(s, 1)))
}
