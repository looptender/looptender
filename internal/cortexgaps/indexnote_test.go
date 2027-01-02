package cortexgaps

import (
	"reflect"
	"testing"

	"github.com/looptender/looptender/internal/cortexindex"
)

func TestCheckFollowsAMarkedIndexNote(t *testing.T) {
	second := cortexindex.File{Path: "older-notes.md", Content: []byte("---\nmemory_index: true\n---\n\n- [Route](example-route.md) — fictional\n")}
	in := fixture()
	in.Files = append(in.Files, second)
	in.Index = []byte("- [Release](example-release.md) — fictional\n- [Older notes](older-notes.md) — second index\n")
	if r := Check(in); r.Total() != 0 {
		t.Fatalf("a split index: %+v", r.Gaps)
	}
	in.Index = []byte("- [Release](example-release.md) — fictional\n")
	want := []Gap{
		{Kind: NoteNotIndexed, File: "example-route.md", Target: "example-route.md"},
		{Kind: NoteNotIndexed, File: "older-notes.md", Target: "older-notes.md"},
	}
	if r := Check(in); !reflect.DeepEqual(r.Gaps, want) {
		t.Fatalf("an index note the index does not link: %+v", r.Gaps)
	}
}
