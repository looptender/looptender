package scenario

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var releases = []string{"v0.1.0", "v0.1.1", "v0.1.2", "v0.1.3", "v0.1.4", "v0.1.5"}

var upgradeStart = time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)

func (w *World) Adopt(release string) {
	w.t.Helper()
	dir := filepath.Join(w.Root, "setup")
	src := filepath.Join("testdata", "released", release, "state")
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		dst := filepath.Join(dir, "state", rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o700)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o600)
	})
	if err != nil {
		w.t.Fatal(err)
	}
	w.Config = filepath.Join(dir, "keepgoing.yaml")
	cfg := fmt.Sprintf("version: 1\nloop:\n  name: example-loop\n  state_dir: state\n  adapter: bb\n  provider: claude-code\n  bb: {thread: %s, cli: %q}\n  prompt: %s\n  report: {events: [await_user, complete, error]}\n",
		primaryThread, w.BinPath("bb"), scenarioTask)
	if err := os.WriteFile(w.Config, []byte(cfg), 0o600); err != nil {
		w.t.Fatal(err)
	}
	th := w.Thread(primaryThread)
	th.events = []map[string]any{
		{"seq": 1, "type": "turn/started", "createdAt": 1772442060000, "data": map[string]any{}},
		{"seq": 2, "type": "provider/error", "createdAt": 1772442600000, "data": map[string]any{"willRetry": false, "errorInfo": map[string]any{"category": "unknown", "httpStatusCode": nil, "providerCode": "unknown"}}},
	}
	th.writeLog()
	th.Set("error")
}

func TestScenarioUpgradeFromEachRelease(t *testing.T) {
	t.Parallel()
	for _, release := range releases {
		t.Run(release, func(t *testing.T) {
			t.Parallel()
			w := NewWorld(t, upgradeStart)
			w.Adopt(release)
			primary := w.Thread(primaryThread)

			s := w.Tick()
			w.Check(s, "the hold survives the upgrade", all(
				action(s, "none"), reasonIs(s, "awaiting user"), nothingSent(s), noCalls(s), noReports(s), holds(s, "awaitingUser"),
				check(s.Status.Control.Note == "Fictional: choose the release name", "note %q", s.Status.Control.Note),
				savedCounters(s, 1, "2026-03-02T09:11:00Z"),
			))
			wantHistory := 1
			if release >= "v0.1.3" {
				wantHistory = 2
			}
			w.Check(s, "earlier history is still readable", check(s.Timeline.Sources.retained("incidents.json") >= wantHistory,
				"timeline retains %d incident records, want at least %d", s.Timeline.Sources.retained("incidents.json"), wantHistory))

			s = w.Control("resume")
			w.Check(s, "resume", all(exit(s, 0), holds(s), nothingSent(s)))
			w.Advance(time.Minute)
			s = w.Tick()
			w.Check(s, "one recovery after resume", all(
				action(s, "reprompt"), sentExactly(s, Send{Kind: "retry", Thread: primaryThread}), holds(s), noReports(s),
			))
			w.Advance(5 * time.Minute)
			s = w.Tick()
			w.Check(s, "left to work", all(action(s, "none"), reasonIs(s, "active"), nothingSent(s)))

			w.Commit("feat: fictional work after the upgrade")
			primary.FinishTurn()
			w.Advance(5 * time.Minute)
			s = w.Tick()
			w.Check(s, "wake after progress", all(action(s, "wake"), sentExactly(s, Send{Kind: "tell", Thread: primaryThread, Mode: "auto"}), sentContains(s, scenarioTask)))
			w.Advance(10 * time.Minute)
			primary.FinishTurn()
			s = w.AgentRuns("complete", "--note", "Fictional task verified")
			w.Check(s, "complete", all(exit(s, 0), holds(s, "completed"), reported(s, "keepgoing.complete")))
			w.Advance(5 * time.Minute)
			s = w.Tick()
			w.Check(s, "completed", all(action(s, "none"), reasonIs(s, "completed"), nothingSent(s), noCalls(s)))
			w.Check(s, "two sends in the whole journey", journeySends(w, primaryThread, "retry", "tell"))
		})
	}
}

func savedCounters(s *Step, reprompts int, lastWake string) error {
	var st struct {
		State struct {
			Reprompts  int       `json:"reprompts"`
			LastWakeAt time.Time `json:"lastWakeAt"`
		} `json:"state"`
	}
	if err := json.Unmarshal([]byte(s.Status.Raw), &st); err != nil {
		return err
	}
	want, _ := time.Parse(time.RFC3339, lastWake)
	return check(st.State.Reprompts == reprompts && st.State.LastWakeAt.Equal(want),
		"saved counters: %d re-prompts, last send %s; want %d, %s", st.State.Reprompts, st.State.LastWakeAt.Format(time.RFC3339), reprompts, lastWake)
}

func TestScenarioFilesFromANewerBuild(t *testing.T) {
	t.Parallel()
	adopted := func(t *testing.T) (*World, string) {
		w := NewWorld(t, upgradeStart)
		w.Adopt("v0.1.5")
		w.Tick()
		s := w.Control("resume")
		w.Check(s, "resume", all(exit(s, 0), holds(s)))
		w.Advance(time.Minute)
		return w, filepath.Join(filepath.Dir(w.Config), "state")
	}
	sends := func(w *World) []Send {
		var all []Send
		readLines(w.t, filepath.Join(w.world, "sends.jsonl"), &all)
		return all
	}

	t.Run("incident journal with a newer schema", func(t *testing.T) {
		t.Parallel()
		w, state := adopted(t)
		rewriteJSON(t, filepath.Join(state, "incidents.json"), func(v map[string]any) {
			v["schemaVersion"] = v["schemaVersion"].(float64) + 1
		})
		journal, _ := os.ReadFile(filepath.Join(state, "incidents.json"))

		r := w.Run("tick", "-c", w.Config, "--now", w.stamp())
		got := sends(w)
		if r.Code != 1 || !strings.Contains(r.Stderr, "tick: incident history unavailable; check private state storage") ||
			!strings.Contains(r.Stdout, `"warnings":["incident history write failed; diagnostic evidence is incomplete"]`) ||
			!strings.Contains(r.Stdout, `"action":"reprompt"`) || len(got) != 1 || got[0].Kind != "retry" {
			t.Fatalf("check under a newer journal: exit %d, sent %s\n%s%s", r.Code, describeSends(got), r.Stdout, r.Stderr)
		}
		if after, _ := os.ReadFile(filepath.Join(state, "incidents.json")); string(after) != string(journal) {
			t.Fatal("the newer journal was rewritten")
		}
		if r := w.Run("status", "-c", w.Config, "--json", "--now", w.stamp()); r.Code != 0 {
			t.Fatalf("status: exit %d %s", r.Code, r.Stderr)
		}
		tl := w.Run("timeline", "-c", w.Config)
		if tl.Code != 1 || !strings.Contains(tl.Stdout, "source incidents.json: unavailable; schema 0; retained 0; dropped 0") {
			t.Fatalf("timeline: exit %d\n%s", tl.Code, tl.Stdout)
		}
		p := w.Run("pause", "-c", w.Config)
		if p.Code != 1 || !strings.Contains(p.Stdout, "example-loop: paused") ||
			!strings.Contains(p.Stderr, "warning: control saved; incident history write failed; diagnostic evidence is incomplete") {
			t.Fatalf("pause: exit %d\n%s%s", p.Code, p.Stdout, p.Stderr)
		}
		w.Advance(20 * time.Minute)
		r = w.Run("tick", "-c", w.Config, "--now", w.stamp())
		if r.Code != 1 || !strings.Contains(r.Stdout, `"reason":"paused"`) || len(sends(w)) != 1 {
			t.Fatalf("paused check: exit %d, %d sends\n%s%s", r.Code, len(sends(w)), r.Stdout, r.Stderr)
		}
	})

	t.Run("run graph with a newer record kind", func(t *testing.T) {
		t.Parallel()
		w, state := adopted(t)
		rewriteJSON(t, filepath.Join(state, "graph.json"), func(v map[string]any) {
			runs := v["runs"].([]any)
			runs[0].(map[string]any)["origin"] = "origin_from_a_newer_build"
		})
		graph, _ := os.ReadFile(filepath.Join(state, "graph.json"))

		r := w.Run("tick", "-c", w.Config, "--now", w.stamp())
		got := sends(w)
		if r.Code != 0 || !strings.Contains(r.Stdout, `"action":"reprompt"`) || len(got) != 1 || got[0].Kind != "retry" ||
			!strings.Contains(r.Stdout, graphWarning) {
			t.Fatalf("check under a newer graph: exit %d, sent %s\n%s%s", r.Code, describeSends(got), r.Stdout, r.Stderr)
		}
		if after, _ := os.ReadFile(filepath.Join(state, "graph.json")); string(after) != string(graph) {
			t.Fatal("the newer graph was rewritten")
		}
		rn := w.Run("runs", "-c", w.Config, "--json")
		var report struct {
			Loops []struct {
				Graph struct {
					Availability string `json:"availability"`
				} `json:"graph"`
				Current any `json:"current"`
			} `json:"loops"`
		}
		if err := json.Unmarshal([]byte(rn.Stdout), &report); err != nil || len(report.Loops) != 1 {
			t.Fatalf("runs: exit %d %v\n%s", rn.Code, err, rn.Stdout)
		}
		if g := report.Loops[0].Graph; rn.Code != 1 || g.Availability != "corrupt" || report.Loops[0].Current != nil {
			t.Fatalf("runs under a newer graph: exit %d, graph %q, current %v", rn.Code, g.Availability, report.Loops[0].Current)
		}
		if text := w.Run("runs", "-c", w.Config); text.Code != 1 || !strings.Contains(text.Stdout, "graph: corrupt") || !strings.Contains(text.Stdout, "waiting on: unknown (graph_unavailable)") {
			t.Fatalf("runs text: exit %d\n%s", text.Code, text.Stdout)
		}
	})
}

const graphWarning = `"warnings":["run reference record unavailable; discovery evidence is incomplete"]`

func rewriteJSON(t *testing.T, path string, edit func(map[string]any)) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	edit(v)
	if b, err = json.Marshal(v); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}
