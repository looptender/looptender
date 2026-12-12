package scenario

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const v040Fixtures = "testdata/released/v0.4.0/loops"

var v040Start = time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)

var v040Failed = []map[string]any{
	{"seq": 1, "type": "turn/started", "createdAt": 1772442060000, "data": map[string]any{}},
	{"seq": 2, "type": "provider/error", "createdAt": 1772442600000, "data": map[string]any{"willRetry": false, "errorInfo": map[string]any{"category": "unknown", "httpStatusCode": nil, "providerCode": "unknown"}}},
}

var v040Started = v040Failed[:1]

func (w *World) AdoptV040(name string) string {
	w.t.Helper()
	src := filepath.Join(v040Fixtures, name)
	dir := filepath.Join(w.Root, name)
	replace := strings.NewReplacer(
		"/fictional/upgrade/loops/"+name, filepath.ToSlash(dir),
		"/fictional/upgrade/bin", filepath.ToSlash(w.bin),
		"/fictional/upgrade/project", filepath.ToSlash(w.Project),
	)
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		dst := filepath.Join(dir, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o700)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, []byte(replace.Replace(string(b))), 0o600)
	})
	if err != nil {
		w.t.Fatal(err)
	}
	prompt, err := os.ReadFile(filepath.Join(dir, "prompt.md"))
	if err != nil {
		w.t.Fatal(err)
	}
	sum := sha256.Sum256(prompt)
	rewriteJSON(w.t, filepath.Join(dir, "prompt.md.wake-policy.json"), func(v map[string]any) {
		v["sha256"] = hex.EncodeToString(sum[:])
	})
	w.Config = filepath.Join(dir, "looptender.yaml")
	return filepath.Join(dir, "state")
}

func journalSchema(t *testing.T, state string) (int, int) {
	t.Helper()
	var j struct {
		SchemaVersion int   `json:"schemaVersion"`
		Records       []any `json:"records"`
	}
	b, err := os.ReadFile(filepath.Join(state, "incidents.json"))
	if err == nil {
		err = json.Unmarshal(b, &j)
	}
	if err != nil {
		t.Fatal(err)
	}
	return j.SchemaVersion, len(j.Records)
}

func allowanceUsed(t *testing.T, state string) int {
	t.Helper()
	var l struct {
		Used int `json:"used"`
	}
	b, err := os.ReadFile(filepath.Join(state, "sends.json"))
	if err == nil {
		err = json.Unmarshal(b, &l)
	}
	if err != nil {
		t.Fatal(err)
	}
	return l.Used
}

func goalRevision(w *World) (string, int) {
	w.t.Helper()
	r := w.Run("goal", "show", "-c", w.Config, "--json")
	var g struct {
		ID       string `json:"id"`
		Revision int    `json:"revision"`
	}
	if r.Code != 0 || json.Unmarshal([]byte(r.Stdout), &g) != nil {
		w.t.Fatalf("goal show: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	return g.ID, g.Revision
}

func TestScenarioUpgradeFromV040(t *testing.T) {
	t.Parallel()
	loops := []struct {
		name, thread, status string
		events               []map[string]any
		hold, reason, note   string
	}{
		{"bb-await", "thr_example_await", "error", v040Failed, "awaitingUser", "awaiting user", "Fictional: choose the release name"},
		{"bb-paused", "thr_example_paused", "active", v040Started, "paused", "paused", "Fictional: paused for a review"},
		{"bb-complete", "thr_example_complete", "idle", v040Started, "completed", "completed", "Fictional task verified"},
		{"bb-active", "thr_example_active", "active", v040Started, "", "active", ""},
		{"headless-stopped", "", "", nil, "stop", "stop requested; session not running", "Fictional: stopped by a person"},
	}
	for _, l := range loops {
		t.Run(l.name, func(t *testing.T) {
			t.Parallel()
			w := NewWorld(t, v040Start)
			state := w.AdoptV040(l.name)
			if l.thread == "" {
				w.Headless = "claude"
			} else {
				th := w.Thread(l.thread)
				th.events = l.events
				th.writeLog()
				th.Set(l.status)
			}
			wantSchema, wantRecords := journalSchema(t, state)
			usedBefore := allowanceUsed(t, state)
			control, err := os.ReadFile(filepath.Join(state, "control.json"))
			if err != nil {
				t.Fatal(err)
			}

			if r := w.Run("validate", "-c", w.Config); r.Code != 0 {
				t.Fatalf("validate on a v0.4.0 loop: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
			}
			s := w.Tick()
			want := []string{}
			if l.hold != "" {
				want = append(want, l.hold)
			}
			w.Check(s, "the first check after the upgrade", all(
				action(s, "none"), reasonIs(s, l.reason), nothingSent(s), noReports(s), holds(s, want...),
				check(s.Status.Control.Note == l.note, "note %q, want %q", s.Status.Control.Note, l.note),
				check(allowanceUsed(t, state) == usedBefore, "send allowance used %d, was %d", allowanceUsed(t, state), usedBefore),
			))
			if l.hold != "" {
				w.Check(s, "a held check runs no agent command", noCalls(s))
			}
			schema, records := journalSchema(t, state)
			w.Check(s, "the journal keeps its schema and its records", all(
				check(wantSchema == 15 && schema == wantSchema, "journal schema %d after the check, %d in the v0.4.0 fixture", schema, wantSchema),
				check(records > wantRecords, "journal has %d records after the check, %d before", records, wantRecords),
				check(s.Timeline.Sources.retained("incidents.json") >= wantRecords, "timeline retains %d records, the v0.4.0 journal had %d", s.Timeline.Sources.retained("incidents.json"), wantRecords),
			))
			after, _ := os.ReadFile(filepath.Join(state, "control.json"))
			w.Check(s, "the control record is untouched by a check", check(string(after) == string(control), "control.json changed:\n%s\n%s", control, after))
			if r := w.Run("doctor", "-c", w.Config, "--json"); r.Code != 0 && r.Code != 1 {
				t.Fatalf("doctor on a v0.4.0 loop: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
			}
			var calls [][]string
			readLines(t, filepath.Join(w.world, "calls.jsonl"), &calls)
			w.callsSeen = len(calls)

			switch l.name {
			case "bb-await":
				w.Check(s, "re-prompt count and last send kept", savedCounters(s, 1, "2026-12-01T09:11:00Z"))
				id, rev := goalRevision(w)
				w.Check(s, "the goal keeps its second revision", check(strings.HasPrefix(id, "goal_") && rev == 2, "goal %s revision %d", id, rev))
				s = w.Control("resume")
				w.Check(s, "resume", all(exit(s, 0), holds(s), nothingSent(s)))
				w.Advance(time.Minute)
				s = w.Tick()
				w.Check(s, "one recovery after resume", all(
					action(s, "reprompt"), sentExactly(s, Send{Kind: "retry", Thread: l.thread}), holds(s),
					check(allowanceUsed(t, state) == usedBefore+1, "send allowance used %d, want %d", allowanceUsed(t, state), usedBefore+1),
				))
			case "bb-complete":
				var c struct {
					Completion struct {
						GoalID       string `json:"goal_id"`
						GoalRevision int    `json:"goal_revision"`
					} `json:"completion"`
				}
				json.Unmarshal(after, &c)
				id, rev := goalRevision(w)
				w.Check(s, "the completion still names the goal revision it declared", check(c.Completion.GoalID == id && c.Completion.GoalRevision == rev && rev == 1, "completion %+v, goal %s revision %d", c.Completion, id, rev))
			case "bb-paused":
				s = w.Control("resume")
				w.Check(s, "resume", all(exit(s, 0), holds(s), nothingSent(s)))
				w.Advance(5 * time.Minute)
				s = w.Tick()
				w.Check(s, "a working session is left alone after resume", all(action(s, "none"), reasonIs(s, "active"), nothingSent(s)))
			default:
				w.Advance(10 * time.Minute)
				s = w.Tick()
				w.Check(s, "a second check sends nothing", all(action(s, "none"), nothingSent(s)))
			}
		})
	}
}
