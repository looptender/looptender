package supervise

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
)

func writeObservedLanes(t *testing.T, dir string, lanes ...nativelane.Lane) {
	t.Helper()
	f := nativelane.File{Version: nativelane.Version, Enabled: true, MaxActive: 2, MaxPerDay: 4, Lanes: lanes}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(nativelane.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nativelane.Dir(dir), "lanes.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAFinishedLaneSendsNothingToAnObservedSession(t *testing.T) {
	settled := t0.Add(-time.Hour)
	lane := nativelane.Lane{ID: "docs-page", Loop: "example", Route: "lane-docs", Adapter: "claude", SpawnedAt: t0.Add(-2 * time.Hour), State: nativelane.Settled, Outcome: "complete", SettledAt: &settled}
	for name, tc := range map[string]struct {
		send       string
		observed   bool
		wantSends  int
		wantNotice bool
	}{
		"observed, never woken":     {"", true, 0, false},
		"observed, wake only":       {config.SessionpipeSendWakeOnly, true, 1, false},
		"control: an ordinary loop": {"", false, 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, true, false)
			if tc.observed {
				w.cfg.Loop.Agent = config.Agent{Adapter: config.SessionpipeAdapter, Provider: config.SessionpipeAdapter, Group: config.SessionpipeAdapter,
					Sessionpipe: &config.Sessionpipe{Session: "claude-code:example", EventsFile: "/example/events.jsonl", Send: tc.send}}
				w.cfg.Loop.LaneRoutes = []config.LaneRoute{{ID: "lane-docs", Agent: config.Agent{Adapter: "claude", Provider: "claude-code", Claude: &config.Claude{Workdir: "/example/app"}}}}
			}
			if tc.send != "" || !tc.observed {
				w.cfg.Loop.Prompt = "Fictional wake text."
			}
			p := w.primary(decide.Observation{State: decide.Idle})
			writeObservedLanes(t, w.dir, lane)
			for i := range 3 {
				runTick(t, w, t0.Add(time.Duration(i)*3*time.Hour))
			}
			if tc.wantSends == 0 && len(p.sent) != 0 {
				t.Fatalf("sent %q", p.sent)
			}
			if tc.wantSends > 0 && len(p.sent) == 0 {
				t.Fatal("a finished lane stopped every wake")
			}
			noticed := strings.Contains(strings.Join(p.sent, "\n"), "Looptender lane docs-page")
			if noticed != tc.wantNotice {
				t.Fatalf("lane notice sent %v, want %v: %q", noticed, tc.wantNotice, p.sent)
			}
			f, _, err := nativelane.Load(w.dir)
			if err != nil || len(f.Lanes) != 1 {
				t.Fatalf("lanes record: %+v %v", f, err)
			}
			if announced := f.Lanes[0].AnnouncedAt != nil; announced != tc.wantNotice {
				t.Fatalf("announced %v, want %v", announced, tc.wantNotice)
			}
		})
	}
}
