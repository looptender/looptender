package cortexindex

import (
	"reflect"
	"strings"
	"testing"
)

func indexNoteFile(path, mark, body string) File {
	return File{Path: path, Content: []byte("---\nname: " + strings.TrimSuffix(path, ".md") + "\ndescription: More fictional notes, by date\n" + mark + "---\n\n" + body)}
}

func splitMemory(second File, index string) Input {
	files := []File{
		{Path: IndexName, Content: []byte(index)},
		noteFile("harbour-map.md", "name: harbour-map\ndescription: Where the example harbour map tiles are kept"),
		noteFile("queue-size.md", "name: queue-size\ndescription: The example queue keeps ten jobs at once"),
		noteFile("glacier-dashboard.md", "name: glacier-dashboard\ndescription: The fictional glacier dashboard and its panels"),
		second,
	}
	return Input{Index: []byte(index), Files: files, Stat: func(string) string { return TargetMissing }}
}

const (
	indexNoteMark  = IndexNoteKey + ": true\n"
	linkedIndex    = "- [Harbour map](harbour-map.md) — tiles\n- [Older notes](older-notes.md) — second index\n"
	unlinkedIndex  = "- [Harbour map](harbour-map.md) — tiles\n"
	secondListsTwo = "- [Queue size](queue-size.md) — ten jobs\n- [Glacier dashboard](glacier-dashboard.md) — panels\n"
)

func TestANoteListedByAMarkedIndexNoteCountsAsIndexed(t *testing.T) {
	r := Check(splitMemory(indexNoteFile("older-notes.md", indexNoteMark, secondListsTwo), linkedIndex))
	if len(r.Findings) != 0 {
		t.Fatalf("findings = %+v", r.Findings)
	}
	want := []IndexSource{{Path: IndexName, Targets: 2}, {Path: "older-notes.md", Targets: 2}}
	if !reflect.DeepEqual(r.Indexes, want) {
		t.Fatalf("indexes = %+v, want %+v", r.Indexes, want)
	}
}

func TestIndexNotesThatDoNotCount(t *testing.T) {
	for _, c := range []struct {
		name   string
		second File
		index  string
		want   []string
	}{
		{"linked but not marked", indexNoteFile("older-notes.md", "", secondListsTwo), linkedIndex, []string{"glacier-dashboard.md", "queue-size.md"}},
		{"marked as false", indexNoteFile("older-notes.md", IndexNoteKey+": false\n", secondListsTwo), linkedIndex, []string{"glacier-dashboard.md", "queue-size.md"}},
		{"mark under another key", indexNoteFile("older-notes.md", "metadata:\n  "+indexNoteMark, secondListsTwo), linkedIndex, []string{"glacier-dashboard.md", "queue-size.md"}},
		{"marked but not linked from the index", indexNoteFile("older-notes.md", indexNoteMark, secondListsTwo), unlinkedIndex, []string{"glacier-dashboard.md", "older-notes.md", "queue-size.md"}},
		{"a note in neither", indexNoteFile("older-notes.md", indexNoteMark, "- [Queue size](queue-size.md) — ten jobs\n"), linkedIndex, []string{"glacier-dashboard.md"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := Check(splitMemory(c.second, c.index))
			if got := targets(findings(r, FindingUnindexedNote)); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("unindexed = %v, want %v", got, c.want)
			}
		})
	}
}

func TestAnIndexNoteInsideAnIndexNoteIsNotFollowed(t *testing.T) {
	in := splitMemory(indexNoteFile("older-notes.md", indexNoteMark, "- [Queue size](queue-size.md) — ten jobs\n- [Oldest notes](oldest-notes.md) — third index\n"), linkedIndex)
	in.Files = append(in.Files, indexNoteFile("oldest-notes.md", indexNoteMark, "- [Glacier dashboard](glacier-dashboard.md) — panels\n- [Older notes](older-notes.md) — back again\n"))
	r := Check(in)
	if got := targets(findings(r, FindingUnindexedNote)); !reflect.DeepEqual(got, []string{"glacier-dashboard.md"}) {
		t.Fatalf("unindexed = %v", got)
	}
	want := []IndexSource{{Path: IndexName, Targets: 2}, {Path: "older-notes.md", Targets: 2}}
	if !reflect.DeepEqual(r.Indexes, want) {
		t.Fatalf("indexes = %+v, want %+v", r.Indexes, want)
	}
}

func TestAnIndexNoteLinkToAMissingFileIsReported(t *testing.T) {
	r := Check(splitMemory(indexNoteFile("older-notes.md", indexNoteMark, secondListsTwo+"- [Gone](gone-note.md) — removed\n"), linkedIndex))
	missing := findings(r, FindingMissingTarget)
	if len(missing) != 1 || missing[0].Target != "gone-note.md" || len(missing[0].Lines) != 0 {
		t.Fatalf("missing = %+v", missing)
	}
	if want := "older-notes.md line 9 links gone-note.md, which is not in the memory directory"; !reflect.DeepEqual(missing[0].Evidence, []string{want}) {
		t.Fatalf("evidence = %q", missing[0].Evidence)
	}
}

func TestListedInIndexNotesNamesTheIndexNote(t *testing.T) {
	in := splitMemory(indexNoteFile("older-notes.md", indexNoteMark, "- [Harbour map](harbour-map.md) — tiles\n"+secondListsTwo), linkedIndex)
	want := map[string]string{"queue-size.md": "older-notes.md", "glacier-dashboard.md": "older-notes.md"}
	if got := ListedInIndexNotes(in.Index, in.Files); !reflect.DeepEqual(got, want) {
		t.Fatalf("listed = %v, want %v", got, want)
	}
	if got := ListedInIndexNotes([]byte(unlinkedIndex), in.Files); len(got) != 0 {
		t.Fatalf("an index note the index does not link listed %v", got)
	}
}
