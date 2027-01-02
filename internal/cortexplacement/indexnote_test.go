package cortexplacement

import (
	"testing"

	"github.com/looptender/looptender/internal/cortexindex"
	"github.com/looptender/looptender/internal/cortexrecall"
)

func olderNotes(mark, body string) cortexrecall.File {
	return cortexrecall.File{Path: "older-notes.md", Content: []byte("---\nname: older-notes\ndescription: More fictional notes, by date\n" + mark + "metadata:\n  type: reference\n---\n\n" + body + "\n")}
}

func TestANoteAnIndexNoteListsIsNotProposedAsAnAddition(t *testing.T) {
	note := fictionalNote("harbour-map", "feedback", "Finding the harbour map tiles", "Tiles are in the example bucket.")
	listing := "- [Harbour map](harbour-map.md) — Finding the harbour map tiles"
	mark := cortexindex.IndexNoteKey + ": true\n"
	for _, c := range []struct {
		name   string
		second cortexrecall.File
		linked bool
		want   []string
		reason int
	}{
		{"listed by a marked index note the index links", olderNotes(mark, listing), true, nil, 1},
		{"the second index is not marked", olderNotes("", listing), true, []string{"promote +harbour-map.md"}, 0},
		{"the second index is not linked from the index", olderNotes(mark, listing), false, []string{"promote +harbour-map.md"}, 0},
		{"the index note does not list it", olderNotes(mark, "Nothing listed."), true, []string{"promote +harbour-map.md"}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := newMemory()
			m.add(note)
			if c.linked {
				m.indexed(c.second)
			} else {
				m.add(c.second)
			}
			m.opens("harbour-map.md", 5, 10)
			m.opens("older-notes.md", 1, 5)
			r := m.propose(t)
			wantChanges(t, r, c.want...)
			if r.NotPromoted[ReasonInIndexNote] != c.reason {
				t.Fatalf("not promoted = %v", r.NotPromoted)
			}
		})
	}
}

func TestAnIndexNoteKeepsItsIndexLine(t *testing.T) {
	listing := "- [Harbour map](harbour-map.md) — Finding the harbour map tiles"
	mark := cortexindex.IndexNoteKey + ": true\n"
	m := newMemory()
	m.add(fictionalNote("harbour-map", "feedback", "Finding the harbour map tiles", "Tiles are in the example bucket."))
	m.indexed(olderNotes(mark, listing))
	r := m.propose(t)
	wantChanges(t, r)
	if r.Kept[ReasonIndexNote] != 1 {
		t.Fatalf("kept = %v", r.Kept)
	}
	for name, note := range map[string]cortexrecall.File{
		"no mark":                       olderNotes("", "The older notes are at https://notes.example.com."),
		"the mark on an ordinary note":  olderNotes(mark, "The older notes are at https://notes.example.com."),
		"the mark and a missing target": olderNotes(mark, listing),
	} {
		plain := newMemory()
		plain.indexed(note)
		r := plain.propose(t)
		wantChanges(t, r, "demote -older-notes.md")
		if r.Kept[ReasonIndexNote] != 0 {
			t.Fatalf("%s: kept = %v", name, r.Kept)
		}
	}
}
