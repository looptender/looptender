package cortexplacement

import (
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/cortexindex"
	"github.com/looptender/looptender/internal/cortexrecall"
	"github.com/looptender/looptender/internal/cortexrecords"
)

func marked(f cortexrecall.File, value string) cortexrecall.File {
	f.Content = []byte(strings.Replace(string(f.Content), "---\n", "---\nleft_out_of_index: "+value+"\n", 1))
	return f
}

func leftOutOf(t *testing.T, f cortexrecall.File, unread bool) cortexindex.LeftOut {
	t.Helper()
	var records []cortexrecords.EvaluatedRecord
	if hasRecordBlock(f) && !unread {
		res, err := cortexrecords.Evaluate([]cortexrecords.MarkdownFile{{RelativePath: f.Path, Content: f.Content}})
		if err != nil {
			t.Fatal(err)
		}
		records = res.Records
	}
	out := LeftOut([]cortexindex.File{{Path: f.Path, Content: f.Content}}, records, unread, nil)
	if len(out) != 1 {
		t.Fatalf("marks = %+v", out)
	}
	return out[0]
}

func TestOnlyPlainNotesCanBeLeftOut(t *testing.T) {
	fact := recordBlock("queue-size", "fact", "agent_claim", "the example queue keeps ten jobs", "")
	for _, c := range []struct {
		name   string
		note   cortexrecall.File
		unread bool
		rule   string
	}{
		{"old results", fictionalNote("spring-results", "project", "Example results from spring", "Only two runs passed; a third should follow."), false, ""},
		{"reference", fictionalNote("tile-page", "reference", "Example tile page", "Reached from the map note."), false, ""},
		{"plain fact record", fictionalNote("queue-size", "project", "Example queue size", fact), false, ""},
		{"rule in a plain fact", fictionalNote("queue-size", "project", "Example queue size", recordBlock("queue-size", "fact", "agent_claim", "the example queue must keep ten jobs", "")), false, "text"},
		{"rule after a record", fictionalNote("queue-size", "project", "Example queue size", fact+"\n\nNever shrink the queue."), false, "text"},
		{"decision record", fictionalNote("blue-theme", "project", "Example blue theme", recordBlock("blue-theme", "person_decision", "recorded_person_statement", "the example theme is blue", "")), false, "person_decision"},
		{"obligation record", fictionalNote("reconcile-run", "project", "Example reconcile run", recordBlock("reconcile-run", "lane_obligation", "agent_claim", "run the example reconcile", "")), false, "lane_obligation"},
		{"control note", fictionalNote("pause-note", "reference", "Example pause", recordBlock("pause-note", "control_note", "control_reference", "the example loop is paused", "")), false, "control_note"},
		{"records unread", fictionalNote("queue-size", "project", "Example queue size", fact), true, "could not be read"},
		{"feedback type", fictionalNote("quiet-builds", "feedback", "Run builds quietly", "Use the quiet flag."), false, "type is feedback"},
		{"no type", cortexrecall.File{Path: "bare.md", Content: []byte("---\nname: bare\n---\nText.\n")}, false, "no type"},
		{"hold in the description", fictionalNote("release-page", "project", "Example release on hold", "Text."), false, "description"},
		{"only in the description", fictionalNote("deploy-page", "project", "Deploy only on weekdays", "Text."), false, "description"},
		{"decision in the text", fictionalNote("colour-page", "project", "Example colour page", "The owner chose blue."), false, "text"},
		{"instruction in the text", fictionalNote("sign-page", "project", "Example signing page", "Don't sign with the example key."), false, "text"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := leftOutOf(t, marked(c.note, "reached from the rules note"), c.unread)
			if m.Problem != "" || (m.Rule == "") != (c.rule == "") || !strings.Contains(m.Rule, c.rule) {
				t.Fatalf("mark = %+v, want rule %q", m, c.rule)
			}
		})
	}
}

func TestMarkedNoteIsNotProposedAsAnAddition(t *testing.T) {
	plain := fictionalNote("harbour-map", "reference", "Finding the harbour map tiles", "Tiles are in the example bucket.")
	for _, c := range []struct {
		name, reason string
		note         cortexrecall.File
	}{
		{"plain note", ReasonLeftOut, marked(plain, "reached from the map note")},
		{"rule", ReasonLeftOutRule, marked(fictionalNote("harbour-map", "feedback", "Finding the harbour map tiles", "Text."), "history")},
		{"malformed", "", marked(plain, "true")},
		{"not marked", "", plain},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := newMemory()
			m.add(c.note)
			m.opens("harbour-map.md", 5, 10)
			r := m.propose(t)
			if c.reason == "" {
				wantChanges(t, r, "promote +harbour-map.md")
				if said := strings.Contains(strings.Join(r.Proposals[0].Add.Evidence, "\n"), "counts as not marked"); said != (c.name == "malformed") {
					t.Fatalf("evidence = %q", r.Proposals[0].Add.Evidence)
				}
				return
			}
			wantChanges(t, r)
			if !reflect.DeepEqual(r.NotPromoted, map[string]int{c.reason: 1}) {
				t.Fatalf("not promoted = %v", r.NotPromoted)
			}
		})
	}
	t.Run("a marked note with little use is not counted", func(t *testing.T) {
		m := newMemory()
		m.add(marked(plain, "history"))
		m.opens("harbour-map.md", 4, 10)
		if r := m.propose(t); len(r.NotPromoted) != 0 {
			t.Fatalf("not promoted = %v", r.NotPromoted)
		}
	})
}

func TestRemovalNamesTheKey(t *testing.T) {
	m := newMemory()
	m.indexed(staleNote())
	r := m.propose(t)
	wantChanges(t, r, "demote -glacier-dashboard.md")
	if r.Proposals[0].Remove.MarkKey != "left_out_of_index" {
		t.Fatalf("key = %q", r.Proposals[0].Remove.MarkKey)
	}
	m = newMemory()
	m.indexed(marked(staleNote(), "reached from the ice note"))
	r = m.propose(t)
	wantChanges(t, r, "demote -glacier-dashboard.md")
	if c := r.Proposals[0].Remove; c.MarkKey != "" || !strings.Contains(strings.Join(c.Evidence, "\n"), "already has left_out_of_index") {
		t.Fatalf("change = %+v", c)
	}
}

func TestSearchIgnoresTheKey(t *testing.T) {
	plain := staleNote()
	for _, query := range []string{"glacier dashboard", "zebra", ""} {
		want := cortexrecall.Rank([]cortexrecall.File{plain}, query)
		if got := cortexrecall.Rank([]cortexrecall.File{marked(plain, "zebra history")}, query); !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: %v, want %v", query, got, want)
		}
	}
}

func TestReplacedDecisionDoesNotKeepANoteIndexed(t *testing.T) {
	old := marked(fictionalNote("blue-theme", "project", "Example blue theme", recordBlock("theme-v1", "person_decision", "recorded_person_statement", "the example theme is blue", "")), "replaced in spring")
	next := fictionalNote("green-theme", "project", "Example green theme", recordBlock("theme-v2", "person_decision", "recorded_person_statement", "the example theme is green", `, "supersedes": ["theme-v1"]`))
	res, err := cortexrecords.Evaluate([]cortexrecords.MarkdownFile{{RelativePath: old.Path, Content: old.Content}, {RelativePath: next.Path, Content: next.Content}})
	if err != nil {
		t.Fatal(err)
	}
	out := LeftOut([]cortexindex.File{{Path: old.Path, Content: old.Content}, {Path: next.Path, Content: next.Content}}, res.Records, false, nil)
	if len(out) != 1 || out[0].Rule != "" || out[0].Reason != "replaced in spring" {
		t.Fatalf("marks = %+v", out)
	}
	feedback := marked(fictionalNote("quiet-builds", "feedback", "Run builds quietly", "Use the quiet flag."), "replaced in spring")
	files := []cortexindex.File{{Path: feedback.Path, Content: feedback.Content}}
	if out := LeftOut(files, nil, false, []cortexindex.Supersession{{Path: feedback.Path}}); out[0].Rule != "" {
		t.Fatalf("a superseded note reads as a rule: %+v", out)
	}
	if out := LeftOut(files, nil, false, nil); out[0].Rule == "" {
		t.Fatal("the same note in force does not read as a rule")
	}
}
