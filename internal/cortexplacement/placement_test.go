package cortexplacement

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/cortexindex"
	"github.com/looptender/looptender/internal/cortexrecall"
	"github.com/looptender/looptender/internal/cortexrecords"
	"github.com/looptender/looptender/internal/cortexusage"
)

var testNow = time.Date(2030, 6, 30, 12, 0, 0, 0, time.UTC)

const day = 24 * time.Hour

func daysAgo(n int) time.Time { return testNow.Add(-time.Duration(n) * day) }

func fictionalNote(name, typ, desc, body string) cortexrecall.File {
	return cortexrecall.File{Path: name + ".md", Content: []byte("---\nname: " + name + "\ndescription: " + desc + "\nmetadata:\n  type: " + typ + "\n---\n\n" + body + "\n")}
}

func recordBlock(id, kind, provenance, claim, extra string) string {
	verbatim := ""
	if provenance == "recorded_person_statement" {
		verbatim = `, "verbatimStatement": "fictional words"`
	}
	version := 1
	if strings.Contains(extra, "feedback") {
		version = 2
	}
	if provenance == "import" {
		version = 3
	}
	return fmt.Sprintf("```cortex-record\n{\"schemaVersion\": %d, \"id\": %q, \"kind\": %q, \"scope\": \"example/app\", \"claim\": %q, \"status\": \"active\", \"observedAt\": \"2030-01-02T00:00:00Z\", \"provenance\": {\"kind\": %q, \"sourceRef\": \"example-source\"%s}%s}\n```", version, id, kind, claim, provenance, verbatim, extra)
}

type memory struct {
	index []string
	in    Input
}

func newMemory() *memory {
	m := &memory{in: Input{Now: testNow, Recording: true, RecordingFrom: daysAgo(85), Budget: DefaultBudget, Modified: map[string]time.Time{}, Probes: map[string][]byte{}}}
	for i := 0; i < DemoteSessions; i++ {
		m.event(80-i, fmt.Sprintf("session-%02d", i), cortexusage.KindIndexRead)
	}
	return m
}

func (m *memory) event(ago int, session, kind string, ids ...string) {
	m.in.Events = append(m.in.Events, cortexusage.Event{Version: 1, At: daysAgo(ago), Session: session, Kind: kind, IDs: ids, Hits: len(ids)})
}

func (m *memory) opens(note string, sessions, ago int) {
	for i := 0; i < sessions; i++ {
		m.event(ago, fmt.Sprintf("reader-%d", i), cortexusage.KindOpen, note)
	}
}

func (m *memory) add(f cortexrecall.File) {
	m.in.Files = append(m.in.Files, f)
	m.in.Modified[f.Path] = daysAgo(200)
}

func (m *memory) indexed(f cortexrecall.File) {
	m.add(f)
	fm, _ := cortexrecall.ParseFrontMatter(f.Content)
	m.index = append(m.index, "- ["+strings.ReplaceAll(fm.Name, "-", " ")+"]("+f.Path+") — "+fm.Description)
}

func (m *memory) propose(t *testing.T) Report {
	t.Helper()
	in := m.in
	in.Index = []byte(strings.Join(m.index, "\n") + "\n")
	var files []cortexrecords.MarkdownFile
	for _, f := range in.Files {
		if hasRecordBlock(f) {
			files = append(files, cortexrecords.MarkdownFile{RelativePath: f.Path, Content: f.Content})
		}
	}
	if len(files) > 0 {
		res, err := cortexrecords.Evaluate(files)
		if err != nil {
			t.Fatalf("fixture records: %v", err)
		}
		in.Records = res.Records
	}
	in.Files = append([]cortexrecall.File{{Path: "MEMORY.md", Content: in.Index}}, in.Files...)
	return Propose(in)
}

func staleNote() cortexrecall.File {
	return fictionalNote("glacier-dashboard", "reference", "Where the glacier dashboard lives", "The dashboard is at https://glacier.example.com.")
}

func changes(r Report) []string {
	var out []string
	for _, p := range r.Proposals {
		s := p.Kind
		if p.Add != nil {
			s += " +" + p.Add.Path
		}
		if p.Remove != nil {
			s += " -" + p.Remove.Path
		}
		out = append(out, s)
	}
	return out
}

func wantChanges(t *testing.T, r Report, want ...string) {
	t.Helper()
	if got := changes(r); !slices.Equal(got, want) {
		t.Fatalf("proposals = %q, want %q (kept %v, not promoted %v, no removals %v)", got, want, r.Kept, r.NotPromoted, r.NoDemotions)
	}
}

func TestUnopenedReferenceIsProposedWithItsEvidence(t *testing.T) {
	m := newMemory()
	m.indexed(staleNote())
	m.event(20, "session-49", cortexusage.KindRecall, "glacier-dashboard.md")
	r := m.propose(t)
	wantChanges(t, r, "demote -glacier-dashboard.md")
	c := r.Proposals[0].Remove
	if c.Line != 1 || c.Text != m.index[0] {
		t.Fatalf("change = %+v", c)
	}
	evidence := strings.Join(c.Evidence, "\n")
	for _, want := range []string{"not opened since 2030-04-11", "no open of it is in the log", "returned by recall 1 times", "ranks it 1"} {
		if !strings.Contains(evidence, want) {
			t.Fatalf("evidence lacks %q:\n%s", want, evidence)
		}
	}
	if strings.Contains(evidence, "glacier") {
		t.Fatalf("evidence names the note:\n%s", evidence)
	}
	if len(r.Limits) == 0 {
		t.Fatal("limits missing")
	}
}

func TestPlainFactInProjectNoteIsProposed(t *testing.T) {
	m := newMemory()
	m.indexed(fictionalNote("queue-size", "project", "Example queue size measured", recordBlock("queue-size", "fact", "agent_claim", "the example queue keeps ten jobs", "")))
	wantChanges(t, m.propose(t), "demote -queue-size.md")
}

func TestRulesHoldsAndDecisionsAreNeverProposedForRemoval(t *testing.T) {
	cases := []struct {
		name, reason string
		note         cortexrecall.File
	}{
		{"feedback note", ReasonUnmarked, fictionalNote("quiet-builds", "feedback", "Run builds quietly", "Use the quiet flag.")},
		{"plain project note", ReasonUnmarked, fictionalNote("fixture-names", "project", "Fixtures use fictional names", "Use example.com in fixtures.")},
		{"no type", ReasonUnmarked, cortexrecall.File{Path: "takeover.md", Content: []byte("# Takeover\n\nCurrent block.\n")}},
		{"unknown type", ReasonUnmarked, fictionalNote("typo-note", "referense", "Fictional", "Text.")},
		{"hold in the body", ReasonRuleWords, fictionalNote("release-page", "reference", "Example release page", "On hold for the summer.")},
		{"decision in the body", ReasonRuleWords, fictionalNote("colour-page", "reference", "Example colour page", "The owner chose blue.")},
		{"never in the description", ReasonRuleWords, fictionalNote("signing-page", "reference", "Never sign with the example key", "Text.")},
		{"do not", ReasonRuleWords, fictionalNote("deploy-page", "reference", "Example deploy page", "Don't deploy on Fridays.")},
		{"rule in the file name", ReasonRuleWords, fictionalNote("shared-rules", "reference", "Example shared page", "Text.")},
		{"person decision record", ReasonProtectedRecord, fictionalNote("blue-theme", "reference", "Example blue theme", recordBlock("blue-theme", "person_decision", "recorded_person_statement", "the example theme is blue", ""))},
		{"control note record", ReasonProtectedRecord, fictionalNote("pause-note", "reference", "Example pause", recordBlock("pause-note", "control_note", "control_reference", "the example loop is paused", ""))},
		{"fact a person accepted in an import", ReasonProtectedRecord, fictionalNote("tide-tables", "reference", "Example tide tables", recordBlock("tide-tables", "fact", "import", "the example tide tables start in spring", ""))},
		{"record with a cue", ReasonProtectedRecord, fictionalNote("reconcile-run", "project", "Example reconcile run", recordBlock("reconcile-run", "lane_obligation", "agent_claim", "run the example reconcile", `, "fireOn": {"paths": ["internal/example/*.go"]}`))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := newMemory()
			m.indexed(c.note)
			r := m.propose(t)
			wantChanges(t, r)
			if len(r.NoDemotions) != 0 || r.Kept[c.reason] != 1 {
				t.Fatalf("kept = %v, want one %s; no removals %v", r.Kept, c.reason, r.NoDemotions)
			}
		})
	}
	t.Run("rule words only on the index line", func(t *testing.T) {
		m := newMemory()
		m.indexed(staleNote())
		m.index[0] += "; standing"
		if r := m.propose(t); len(r.Proposals) != 0 || r.Kept[ReasonRuleWords] != 1 {
			t.Fatalf("%v kept %v", changes(r), r.Kept)
		}
	})
}

func TestRemovalNeedsEnoughEvidence(t *testing.T) {
	cases := []struct {
		name, reason string
		change       func(*memory)
	}{
		{"log shorter than the window", ReasonLogTooShort, func(m *memory) {
			for i := range m.in.Events {
				m.in.Events[i].At = daysAgo(40)
			}
		}},
		{"too few sessions", ReasonTooFewSessions, func(m *memory) { m.in.Events = m.in.Events[:DemoteSessions-1] }},
		{"history reads are not sessions with memory", ReasonTooFewSessions, func(m *memory) { m.in.Events[3].Kind = cortexusage.KindHistoryRead }},
		{"recording turned on in the window", ReasonRecordingGap, func(m *memory) { m.in.RecordingFrom = daysAgo(10) }},
		{"unread log line", ReasonUnreadLogLines, func(m *memory) { m.in.UnreadLines = 1 }},
		{"records unread", ReasonRecordsUnread, func(m *memory) { m.in.RecordsUnread = true }},
		{"a note could not be read", ReasonScanIncomplete, func(m *memory) { m.in.Acquisition.Skipped = 1 }},
		{"scan cut short", ReasonScanIncomplete, func(m *memory) { m.in.Acquisition.Incomplete = "file_limit" }},
		{"log off", ReasonUsageLogOff, func(m *memory) { m.in.Recording = false }},
		{"log empty", ReasonLogEmpty, func(m *memory) { m.in.Events = nil }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := newMemory()
			m.indexed(staleNote())
			c.change(m)
			r := m.propose(t)
			if len(r.Proposals) != 0 || !slices.Contains(r.NoDemotions, c.reason) {
				t.Fatalf("proposals %v, no removals %v, want %s", changes(r), r.NoDemotions, c.reason)
			}
		})
	}
}

func TestLinesThatStayInTheIndex(t *testing.T) {
	cases := []struct {
		name, reason string
		change       func(*memory)
	}{
		{"opened in the window", ReasonOpened, func(m *memory) { m.event(30, "session-49", cortexusage.KindOpen, "glacier-dashboard.md") }},
		{"opened without a session key", ReasonOpened, func(m *memory) { m.event(30, "", cortexusage.KindOpen, "glacier-dashboard.md") }},
		{"opened between the 60 day mark and the 50th session", ReasonOpened, func(m *memory) { m.event(70, "session-10", cortexusage.KindOpen, "glacier-dashboard.md") }},
		{"file changed in the window", ReasonChanged, func(m *memory) { m.in.Modified["glacier-dashboard.md"] = daysAgo(5) }},
		{"file date unknown", ReasonChanged, func(m *memory) { delete(m.in.Modified, "glacier-dashboard.md") }},
		{"line links two notes", ReasonLineShape, func(m *memory) { m.index[0] += " and [site](https://glacier.example.com)" }},
		{"line has a continuation", ReasonLineShape, func(m *memory) { m.index = append(m.index, "  more about the dashboard") }},
		{"note has two lines", ReasonLineShape, func(m *memory) { m.index = append(m.index, "- [Again](glacier-dashboard.md#part) — a part") }},
		{"search misses it", ReasonNotFound, func(m *memory) { m.index[0] = "- [Zebra](glacier-dashboard.md) — quartz" }},
		{"saved probe unusable", ReasonNotFound, func(m *memory) { m.in.Probes["glacier-dashboard.md"] = nil }},
		{"named in an observation", ReasonNamedMiss, func(m *memory) {
			m.add(fictionalNote("failures", "project", "Example failures", recordBlock("miss-1", "fact", "agent_claim", "glacier-dashboard was missed in an example session", `, "feedback": {"stage": "observation"}`)))
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := newMemory()
			m.indexed(staleNote())
			c.change(m)
			r := m.propose(t)
			if len(r.Proposals) != 0 || r.Kept[c.reason] == 0 {
				t.Fatalf("proposals %v, kept %v, want %s; no removals %v", changes(r), r.Kept, c.reason, r.NoDemotions)
			}
		})
	}
}

func TestAdditionNeedsFiveSessionsInThirtyDays(t *testing.T) {
	note := fictionalNote("harbour-map", "feedback", "Finding the harbour map tiles", "Tiles are in the example bucket.")
	for _, c := range []struct {
		name  string
		opens func(*memory)
		want  []string
	}{
		{"five sessions", func(m *memory) { m.opens("harbour-map.md", 5, 10) }, []string{"promote +harbour-map.md"}},
		{"four sessions", func(m *memory) { m.opens("harbour-map.md", 4, 10); m.opens("harbour-map.md", 4, 9) }, nil},
		{"five sessions too long ago", func(m *memory) { m.opens("harbour-map.md", 5, 31) }, nil},
		{"returned by recall only", func(m *memory) {
			for i := 0; i < 9; i++ {
				m.event(5, fmt.Sprintf("reader-%d", i), cortexusage.KindRecall, "harbour-map.md")
			}
		}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := newMemory()
			m.add(note)
			c.opens(m)
			r := m.propose(t)
			wantChanges(t, r, c.want...)
			if len(c.want) > 0 && r.Proposals[0].Add.Text != "- [Harbour map](harbour-map.md) — Finding the harbour map tiles" {
				t.Fatalf("line = %q", r.Proposals[0].Add.Text)
			}
		})
	}
	t.Run("a young log can still show use", func(t *testing.T) {
		m := newMemory()
		m.in.Events, m.in.RecordingFrom = nil, daysAgo(12)
		m.add(note)
		m.opens("harbour-map.md", 5, 10)
		wantChanges(t, m.propose(t), "promote +harbour-map.md")
	})
	t.Run("already indexed", func(t *testing.T) {
		m := newMemory()
		m.indexed(note)
		m.opens("harbour-map.md", 5, 10)
		wantChanges(t, m.propose(t))
	})
}

func TestAdditionRefusals(t *testing.T) {
	for _, c := range []struct {
		name, reason string
		note         cortexrecall.File
	}{
		{"control record", ReasonControlRecord, fictionalNote("pause-note", "project", "Example pause", recordBlock("pause-note", "control_note", "control_reference", "the example loop is paused", ""))},
		{"no description", ReasonNoDescription, cortexrecall.File{Path: "bare.md", Content: []byte("Bare text.\n")}},
		{"superseded", ReasonSuperseded, cortexrecall.File{Path: "old-map.md", Content: []byte("---\nname: old-map\ndescription: Old example map\nstatus: superseded\n---\n\nOld.\n")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := newMemory()
			m.add(c.note)
			m.opens(c.note.Path, 6, 10)
			r := m.propose(t)
			wantChanges(t, r)
			if r.NotPromoted[c.reason] != 1 {
				t.Fatalf("not promoted = %v, want %s", r.NotPromoted, c.reason)
			}
		})
	}
}

func TestProjectWideDecisionIsProposedAsAnAddition(t *testing.T) {
	m := newMemory()
	m.add(fictionalNote("blue-theme", "feedback", "Example blue theme everywhere", recordBlock("blue-theme", "person_decision", "recorded_person_statement", "the example theme is blue", `, "appliesTo": ["example/*"]`)))
	m.add(fictionalNote("green-page", "feedback", "Example green page", recordBlock("green-page", "person_decision", "recorded_person_statement", "the example page is green", `, "appliesTo": ["example/pages/*"]`)))
	wantChanges(t, m.propose(t), "promote +blue-theme.md")
}

func TestSavedProbeDecidesWhetherSearchReachesTheNote(t *testing.T) {
	lesson := fictionalNote("glacier-tiles", "project", "Refreshing glacier tiles in the example cache", recordBlock("glacier-tiles", "fact", "agent_claim", "refreshing glacier tiles takes ten minutes", ""))
	probes := func(positive string) []byte {
		return []byte(`{"v":1,"positive":["refresh glacier tiles","` + positive + `"],"negative":["rename invoice header","update harbour map"]}`)
	}
	m := newMemory()
	m.indexed(lesson)
	m.in.Probes["glacier-tiles.md"] = probes("glacier tiles cache")
	r := m.propose(t)
	wantChanges(t, r, "demote -glacier-tiles.md")
	if !strings.Contains(strings.Join(r.Proposals[0].Remove.Evidence, "\n"), "saved search probe still passes") {
		t.Fatalf("evidence = %q", r.Proposals[0].Remove.Evidence)
	}
	m.in.Probes["glacier-tiles.md"] = probes("volcano lava")
	if r := m.propose(t); len(r.Proposals) != 0 || r.Kept[ReasonNotFound] != 1 {
		t.Fatalf("proposals %v kept %v", changes(r), r.Kept)
	}
}

func fillIndex(m *memory, lines int, pad string) {
	for i := len(m.index); i < lines; i++ {
		m.index = append(m.index, fmt.Sprintf("- [Site %d](https://example.com/%d)%s", i, i, pad))
	}
}

func usedNotes(m *memory, names ...string) {
	for _, n := range names {
		m.add(fictionalNote(n, "reference", "Reading the example "+strings.ReplaceAll(n, "-", " "), "Fictional."))
		m.opens(n+".md", 5, 10)
	}
}

func TestBudgetCountsTheSameLinesAsTheSizeWarning(t *testing.T) {
	m := newMemory()
	m.index = []string{"# Index", "", "", ""}
	usedNotes(m, "harbour-map")
	m.in.Budget = 4
	r := m.propose(t)
	wantChanges(t, r)
	if r.Size != cortexindex.MeasureSize([]byte("# Index\n\n\n\n")) || r.NotPromoted[ReasonOverBudget] != 1 {
		t.Fatalf("size %+v, not promoted %v", r.Size, r.NotPromoted)
	}
	m.in.Budget = 5
	wantChanges(t, m.propose(t), "promote +harbour-map.md")
}

func TestAdditionsSayWhenTheyPassTheLoadLimit(t *testing.T) {
	for _, c := range []struct {
		name       string
		lines      int
		pad        string
		notes      []string
		each, both string
	}{
		{"room for all", 197, "", []string{"harbour-map", "lighthouse-log"}, cortexindex.SizeClose, cortexindex.SizeClose},
		{"each fits but not both", 199, "", []string{"harbour-map", "lighthouse-log"}, cortexindex.SizeClose, cortexindex.SizeOver},
		{"one line too many", 200, "", []string{"harbour-map"}, cortexindex.SizeOver, cortexindex.SizeOver},
		{"bytes before lines", 100, strings.Repeat("é", 107), []string{"harbour-map"}, cortexindex.SizeOver, cortexindex.SizeOver},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := newMemory()
			m.in.Budget = 1000
			fillIndex(m, c.lines, c.pad)
			usedNotes(m, c.notes...)
			r := m.propose(t)
			if r.Size.State == cortexindex.SizeOver || len(r.Proposals) != len(c.notes) {
				t.Fatalf("size now %+v, proposals %v", r.Size, changes(r))
			}
			for _, p := range r.Proposals {
				if p.SizeAfter.State != c.each {
					t.Fatalf("after %s: %+v", p.Add.Path, p.SizeAfter)
				}
			}
			if r.SizeAfterAdditions.State != c.both {
				t.Fatalf("after all: %+v", r.SizeAfterAdditions)
			}
		})
	}
}

func TestSwapAtTheLimitStaysWithinIt(t *testing.T) {
	m := newMemory()
	m.indexed(staleNote())
	fillIndex(m, 200, "")
	usedNotes(m, "harbour-map")
	r := m.propose(t)
	wantChanges(t, r, "swap +harbour-map.md -glacier-dashboard.md")
	if s := r.Proposals[0].SizeAfter; s.Lines != 200 || s.State != cortexindex.SizeClose {
		t.Fatalf("after the swap: %+v", s)
	}
}

func TestAdditionOverBudgetIsPairedWithTheWeakestRemoval(t *testing.T) {
	m := newMemory()
	m.indexed(staleNote())
	m.indexed(fictionalNote("volcano-dashboard", "reference", "Where the volcano dashboard lives", "At https://volcano.example.com."))
	m.event(85, "early", cortexusage.KindOpen, "glacier-dashboard.md")
	m.add(fictionalNote("harbour-map", "reference", "Finding the harbour map tiles", "Tiles are in the example bucket."))
	m.add(fictionalNote("lighthouse-log", "reference", "Reading the lighthouse log", "Logs are in the example bucket."))
	m.opens("harbour-map.md", 5, 10)
	m.opens("lighthouse-log.md", 7, 10)

	m.in.Budget = 3
	wantChanges(t, m.propose(t), "promote +lighthouse-log.md", "swap +harbour-map.md -volcano-dashboard.md", "demote -glacier-dashboard.md")

	m.in.Budget = 2
	m.in.RecordingFrom = daysAgo(20)
	r := m.propose(t)
	wantChanges(t, r)
	if r.NotPromoted[ReasonOverBudget] != 2 {
		t.Fatalf("not promoted = %v", r.NotPromoted)
	}
}
