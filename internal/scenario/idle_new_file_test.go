package scenario

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestScenarioIdleSpacingCountsANewFileOnceGitTracksIt(t *testing.T) {
	t.Parallel()
	w := NewWorld(t, scenarioStart)
	w.InitHeadless("claude")
	w.Control("enable")
	tick := func(after time.Duration) *Step {
		w.Advance(after)
		return w.Tick()
	}
	s := tick(5 * time.Minute)
	w.Check(s, "the first wake is sent", action(s, "wake"))

	file := filepath.Join(w.Project, "new-page.md")
	if err := os.WriteFile(file, []byte("fictional page\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s = tick(5 * time.Minute)
	w.Check(s, "a new file Git does not track is not progress, and the check says so", all(action(s, "none"), nothingSent(s),
		reasonHas(s, "no commit or tracked-file change seen"), reasonHas(s, "files Git does not track yet are not counted")))
	status := w.Must("status", "-c", w.Config).Stdout
	if !strings.Contains(status, "files Git does not track yet are not counted") || strings.Contains(status, "changed nothing") {
		t.Fatalf("status reads as if the agent did nothing:\n%s", status)
	}

	w.git("add", "new-page.md")
	s = tick(time.Minute)
	w.Check(s, "once Git tracks the file the next check wakes at once", action(s, "wake"))
}
