package cortexrecall

import (
	"strings"
	"testing"
)

func TestCoverage(t *testing.T) {
	files := []File{
		{Path: "a.md", Content: []byte("---\nname: a\ndescription: Example deploys wait for review\n---\n\nUnrelated text.\n")},
		{Path: "b.md", Content: []byte("---\nname: b\n---\n\nFirst line about example caches.\nSecond line names deploys.\n")},
		{Path: "c.md", Content: []byte("---\nname: c\n---\n\nexample\n\n\n\nfiller\nfiller\nfiller\ndeploys\nreview\n")},
		{Path: "d.md", Content: []byte("---\nname: d\n---\n\nNothing related.\n")},
	}
	got := Coverage(files, "example deploys review", 3)
	if len(got) != 3 || got[0].Path != "a.md" || got[0].Share != 1 || !strings.Contains(got[0].Excerpt, "Example deploys wait for review") {
		t.Fatalf("description cover %+v", got)
	}
	if got[1].Path != "c.md" || got[1].Share >= 1 {
		t.Fatalf("terms far apart must not count together %+v", got[1])
	}
	if got := Coverage(files[1:2], "example caches deploys", 3); len(got) != 1 || got[0].Share != 1 || !strings.Contains(got[0].Excerpt, "Second line") {
		t.Fatalf("window across lines %+v", got)
	}
	if got := Coverage(files, "example deploys review", 1); len(got) != 1 {
		t.Fatalf("top 1 %+v", got)
	}
	for _, got := range [][]Cover{Coverage(nil, "example", 3), Coverage(files, "", 3), Coverage(files, "example", 0), Coverage(files[3:], "example", 3)} {
		if len(got) != 0 {
			t.Fatalf("want no cover, got %+v", got)
		}
	}
}
