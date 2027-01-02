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
	want := []IndexSource{{Path: IndexName, Targets: 1}, {Path: "older-notes.md", Targets: 2}}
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
		{"marked but not linked from the index", indexNoteFile("older-notes.md", indexNoteMark, secondListsTwo), unlinkedIndex, []string{"glacier-dashboard.md", "queue-size.md"}},
		{"linked only in prose", indexNoteFile("older-notes.md", indexNoteMark, "The queue size is in [Queue size](queue-size.md), and see [[glacier-dashboard]].\n"), linkedIndex, []string{"glacier-dashboard.md", "queue-size.md"}},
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
	want := []IndexSource{{Path: IndexName, Targets: 1}, {Path: "older-notes.md", Targets: 2}}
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

func TestAMarkedNoteTheIndexDoesNotLinkHasItsOwnFinding(t *testing.T) {
	for _, c := range []struct {
		name     string
		second   File
		proposed string
	}{
		{"with a description", indexNoteFile("older-notes.md", indexNoteMark, secondListsTwo), "- [Older notes](older-notes.md) — More fictional notes, by date"},
		{"without a name or description", File{Path: "older-notes.md", Content: []byte("---\n" + indexNoteMark + "---\n\n" + secondListsTwo)}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := Check(splitMemory(c.second, unlinkedIndex))
			got := findings(r, FindingIndexNoteNotLinked)
			if len(got) != 1 || got[0].Target != "older-notes.md" || got[0].Action != ActionAddLine || got[0].ProposedLine != c.proposed {
				t.Fatalf("findings = %+v", got)
			}
			if r.Counts[FindingIndexNoteNotLinked] != 1 || len(r.Indexes) != 1 {
				t.Fatalf("counts = %v, indexes = %+v", r.Counts, r.Indexes)
			}
		})
	}
	if got := findings(Check(splitMemory(indexNoteFile("older-notes.md", indexNoteMark, secondListsTwo), linkedIndex)), FindingIndexNoteNotLinked); len(got) != 0 {
		t.Fatalf("a linked index note was reported: %+v", got)
	}
}

func TestASupersededNoteAnIndexNoteListsIsStillReported(t *testing.T) {
	in := splitMemory(indexNoteFile("older-notes.md", indexNoteMark, "- [Queue size](queue-size.md) — ten jobs\n- [Glacier dashboard](glacier-dashboard.md) — panels\n"), linkedIndex)
	in.Files[2] = noteFile("queue-size.md", "name: queue-size\ndescription: The example queue keeps ten jobs at once\nstatus: superseded")
	r := Check(in)
	got := findings(r, FindingSupersededIndexed)
	if len(got) != 1 || got[0].Target != "queue-size.md" || got[0].Origin != OriginIndexNote || len(got[0].Lines) != 0 {
		t.Fatalf("superseded = %+v", got)
	}
	if last := got[0].Evidence[len(got[0].Evidence)-1]; last != "older-notes.md line 7 lists queue-size.md" {
		t.Fatalf("evidence = %q", got[0].Evidence)
	}
	if r.SkippedSuperseded != 0 || len(findings(r, FindingUnindexedNote)) != 0 {
		t.Fatalf("skipped superseded = %d, findings = %+v", r.SkippedSuperseded, r.Findings)
	}

	unlisted := splitMemory(indexNoteFile("older-notes.md", indexNoteMark, "- [Glacier dashboard](glacier-dashboard.md) — panels\n"), linkedIndex)
	unlisted.Files[2] = in.Files[2]
	r = Check(unlisted)
	if r.SkippedSuperseded != 1 || len(findings(r, FindingSupersededIndexed)) != 0 {
		t.Fatalf("a superseded note no index lists: skipped = %d, findings = %+v", r.SkippedSuperseded, r.Findings)
	}
}

func TestDuplicateLinesInAnIndexNoteAreReported(t *testing.T) {
	r := Check(splitMemory(indexNoteFile("older-notes.md", indexNoteMark, secondListsTwo+"- [Queue size again](queue-size.md) — repeated\n"), linkedIndex))
	got := findings(r, FindingDuplicateIndexLine)
	if len(got) != 1 || got[0].Target != "queue-size.md" || got[0].Origin != OriginIndexNote || got[0].Reason != "keep older-notes.md line 7, remove the later lines" {
		t.Fatalf("duplicates = %+v", got)
	}
	want := []string{"older-notes.md line 7 opens with a link to queue-size.md", "older-notes.md line 9 opens with a link to queue-size.md"}
	if !reflect.DeepEqual(got[0].Evidence, want) {
		t.Fatalf("evidence = %q", got[0].Evidence)
	}
	if r.Indexes[1].Targets != 2 {
		t.Fatalf("indexes = %+v", r.Indexes)
	}
}

func TestCountsLeaveOutTheIndexNoteAndALinkBackToTheIndex(t *testing.T) {
	in := splitMemory(indexNoteFile("older-notes.md", indexNoteMark, "- [Back to the index](MEMORY.md) — main index\n- [Itself](older-notes.md)\n"+secondListsTwo), linkedIndex)
	r := Check(in)
	want := []IndexSource{{Path: IndexName, Targets: 1}, {Path: "older-notes.md", Targets: 2}}
	if !reflect.DeepEqual(r.Indexes, want) || len(r.Findings) != 0 {
		t.Fatalf("indexes = %+v, findings = %+v", r.Indexes, r.Findings)
	}
	if got := ListedInIndexNotes(in.Index, in.Files); len(got) != 2 || got[IndexName] != "" || got["older-notes.md"] != "" {
		t.Fatalf("listed = %v", got)
	}
}

func TestAMissingTargetSaysWhichIndexItCameFrom(t *testing.T) {
	in := splitMemory(indexNoteFile("older-notes.md", indexNoteMark, secondListsTwo+"- [Gone](gone-note.md) — removed\n"), linkedIndex+"- [Lost](lost-note.md) — removed\n")
	origins := map[string]string{}
	for _, f := range findings(Check(in), FindingMissingTarget) {
		origins[f.Target] = f.Origin
	}
	if want := map[string]string{"gone-note.md": OriginIndexNote, "lost-note.md": OriginMainIndex}; !reflect.DeepEqual(origins, want) {
		t.Fatalf("origins = %v, want %v", origins, want)
	}
}

func TestOnlyAnIndexNoteThatListsANoteIsListing(t *testing.T) {
	listing := splitMemory(indexNoteFile("older-notes.md", indexNoteMark, secondListsTwo), linkedIndex)
	if got := ListingIndexNotes(listing.Index, listing.Files); !reflect.DeepEqual(got, map[string]bool{"older-notes.md": true}) {
		t.Fatalf("listing = %v", got)
	}
	for name, body := range map[string]string{"no pointer line": "An ordinary note that carries the mark.\n", "only a missing note": "- [Gone](gone-note.md) — removed\n", "only itself and the index": "- [Itself](older-notes.md)\n- [Index](MEMORY.md)\n"} {
		in := splitMemory(indexNoteFile("older-notes.md", indexNoteMark, body), linkedIndex)
		if got := ListingIndexNotes(in.Index, in.Files); len(got) != 0 {
			t.Fatalf("%s: listing = %v", name, got)
		}
	}
}
