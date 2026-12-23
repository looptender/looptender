package cortexgaps

import (
	"reflect"
	"testing"

	"github.com/looptender/looptender/internal/cortexindex"
)

func TestDecisionRefsReadsColumnsLabelsAndLinks(t *testing.T) {
	record := []byte(`# Example ledger

| # | Words | Decided | Memory |
| --- | --- | --- | --- |
| 1 | "ship it" | ships | example-release |
| 2 | "just once" | single action | one-off |
| 3 | "two notes" | split | ` + "`example-a`, example-b (see thread)" + ` |

Prose that mentions memory as a word only.
1. Entry. Memory: ` + "`example-route.md`" + `.
- 2030-01-02 03:04 UTC · loop example-coordinator · chose a route Memory: [example-route](../example-route.md)
- Linked [a design](../designs/example-design.md) and [[example-wiki]].
- Memory: none
`)
	got := DecisionRefs(record)
	want := []Ref{
		{5, SourceColumn, "example-release"},
		{7, SourceColumn, "example-a"},
		{7, SourceColumn, "example-b"},
		{10, SourceLabel, "example-route.md"},
		{11, SourceLabel, "../example-route.md"},
		{12, SourceLink, "../designs/example-design.md"},
		{12, SourceWiki, "example-wiki"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("refs\n got %#v\nwant %#v", got, want)
	}
}

func fixture() Input {
	note := func(p, name string) cortexindex.File {
		return cortexindex.File{Path: p, Content: []byte("---\nname: " + name + "\ndescription: fictional " + name + "\n---\nbody\n")}
	}
	return Input{
		Index: []byte("- [Release](example-release.md) — fictional\n- [Route](example-route.md) — fictional\n"),
		Files: []cortexindex.File{
			{Path: "MEMORY.md"},
			note("example-release.md", "example-release"),
			note("example-route.md", "example-route"),
			{Path: "coordinator/DECISIONS.md", Content: []byte("- a Memory: example-release\n- b Memory: [r](../example-route.md)\n- c Memory: one-off\n")},
		},
		Records: DefaultRecords,
	}
}

func TestCheckCleanMemoryHasNoGaps(t *testing.T) {
	r := Check(fixture())
	if r.Total() != 0 || r.DecisionRefs != 2 || !reflect.DeepEqual(r.Records, []string{"coordinator/DECISIONS.md"}) {
		t.Fatalf("clean fixture: %+v", r)
	}
}

func TestCheckFindsEachPlantedGap(t *testing.T) {
	for _, c := range []struct {
		name  string
		plant func(*Input)
		want  Gap
	}{
		{"decision names a missing note", func(in *Input) {
			in.Files[3].Content = append(in.Files[3].Content, []byte("- d Memory: example-never-written\n")...)
		}, Gap{Kind: DecisionNoteMissing, File: "coordinator/DECISIONS.md", Line: 4, Target: "example-never-written.md", Source: SourceLabel}},
		{"note missing from the index", func(in *Input) {
			in.Files = append(in.Files, cortexindex.File{Path: "example-orphan.md", Content: []byte("---\nname: example-orphan\ndescription: fictional orphan\n---\n")})
		}, Gap{Kind: NoteNotIndexed, File: "example-orphan.md", Target: "example-orphan.md"}},
		{"index line points at a missing file", func(in *Input) {
			in.Index = append(in.Index, []byte("- [Gone](example-gone.md) — fictional\n")...)
			in.Stat = func(rel string) string {
				if rel == "example-gone.md" {
					return cortexindex.TargetMissing
				}
				return cortexindex.TargetPresent
			}
		}, Gap{Kind: IndexTargetMissing, File: "MEMORY.md", Line: 3, Target: "example-gone.md"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := fixture()
			c.plant(&in)
			r := Check(in)
			if r.Total() != 1 || !reflect.DeepEqual(r.Gaps[0], c.want) || r.Counts[c.want.Kind] != 1 {
				t.Fatalf("got %+v", r.Gaps)
			}
		})
	}
}

func TestCheckResolvesRecordRelativeAndSubfolderNotes(t *testing.T) {
	in := fixture()
	in.Files = append(in.Files, cortexindex.File{Path: "research/example-study.md", Content: []byte("x")})
	in.Files[3].Content = append(in.Files[3].Content, []byte("- e Memory: `research/example-study.md`\n- f Memory: example-study\n")...)
	if r := Check(in); r.Total() != 0 {
		t.Fatalf("got %+v", r.Gaps)
	}
}

func TestDecisionRefsFollowATableAcrossBlankLinesAndHeadings(t *testing.T) {
	record := []byte(`| # | Words | Decided | Memory |
| --- | --- | --- | --- |
| 1 | "a" | a | example-a |

| 2 | "b" | b | example-b |

## 2030-01-03

| 3 | "c" | c | example-c + example-d (working ledger) and example-keep-and-go |

| Waiting | Since | Owner |
| --- | --- | --- |
| example-not-a-note | 2030-01-03 | person |
| 4 | "d" | d | example-e |
`)
	got := DecisionRefs(record)
	want := []Ref{
		{3, SourceColumn, "example-a"},
		{5, SourceColumn, "example-b"},
		{9, SourceColumn, "example-c"},
		{9, SourceColumn, "example-d"},
		{9, SourceColumn, "example-keep-and-go"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("refs\n got %#v\nwant %#v", got, want)
	}
}

func TestCheckSkipsURLsAndProseMemoryWords(t *testing.T) {
	in := fixture()
	in.Files[3].Content = append(in.Files[3].Content, []byte("- e brief [example-brief.md](file:///private/example/thread-storage/example-brief.md) and [site](https://example.com/x.md)\n- f answers recorded in owner-decisions memory: (1) D1, D6 adopt\n- g Memory: example-never-written\n")...)
	r := Check(in)
	if r.Total() != 1 || r.Gaps[0].Line != 6 || r.Gaps[0].Target != "example-never-written.md" {
		t.Fatalf("got %+v", r.Gaps)
	}
}

func TestDecisionRefsSkipCodeButKeepNamedTokens(t *testing.T) {
	record := []byte("- a ```Memory: example-in-code```\n- b `Memory: example-in-span`\n- c Memory: `example-kept.md`\n```\nMemory: example-in-fence\n```\n- d Memory: example-after-fence\n")
	got := DecisionRefs(record)
	want := []Ref{{3, SourceLabel, "example-kept.md"}, {7, SourceLabel, "example-after-fence"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("refs\n got %#v\nwant %#v", got, want)
	}
}

func TestCheckFlagsAnEmptyNote(t *testing.T) {
	in := fixture()
	in.Files = append(in.Files, cortexindex.File{Path: "example-empty.md", Content: []byte(" \n")})
	r := Check(in)
	if r.Total() != 1 || r.Gaps[0] != (Gap{Kind: NoteEmpty, File: "example-empty.md", Target: "example-empty.md"}) {
		t.Fatalf("%+v", r.Gaps)
	}
}

func TestCheckFollowsLeftOutMarks(t *testing.T) {
	note := func(p, front string) cortexindex.File {
		return cortexindex.File{Path: p, Content: []byte("---\nname: orphan\n" + front + "---\nbody\n")}
	}
	described := "description: fictional orphan\n"
	for _, c := range []struct {
		name string
		file cortexindex.File
		mark cortexindex.LeftOut
		want int
	}{
		{"accepted", note("orphan.md", described), cortexindex.LeftOut{Reason: "history"}, 0},
		{"rule", note("orphan.md", described), cortexindex.LeftOut{Reason: "history", Rule: "it holds a decision"}, 1},
		{"unreadable", note("orphan.md", described), cortexindex.LeftOut{Problem: "no reason is given"}, 1},
		{"rule in a subfolder", note("old/orphan.md", described), cortexindex.LeftOut{Reason: "history", Rule: "it holds a decision"}, 0},
		{"rule with no description", note("orphan.md", ""), cortexindex.LeftOut{Reason: "history", Rule: "it holds a decision"}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := fixture()
			in.Files = append(in.Files, c.file)
			c.mark.Path = c.file.Path
			in.LeftOut = []cortexindex.LeftOut{c.mark}
			if r := Check(in); r.Total() != c.want || r.Counts[NoteNotIndexed] != c.want {
				t.Fatalf("gaps = %+v, want %d", r.Gaps, c.want)
			}
		})
	}
}
