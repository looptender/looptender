package cortexrecall

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func fictionalFiles() []File {
	return []File{
		{Path: "zeta-notes.md", Content: []byte("---\nname: zeta-notes\ndescription: Unrelated fictional notes\nmetadata:\n  type: reference\n---\nNothing about the topic.\n")},
		{Path: IndexName, Content: []byte("- [Release hold](release-hold.md) — owner holds the example release\n- [Zeta](zeta-notes.md)\n")},
		{Path: "release-hold.md", Content: []byte("---\nname: release-hold\ndescription: Owner 2030-01-02 holds the example-app release until docs land\nmetadata:\n  type: project\n---\nOwner said: hold the release.\n**Why:** docs are stale.\n")},
		{Path: "coordinator/DECISIONS.md", Content: []byte("# Decisions\n\n2030-01-03 owner: the release may go after the docs page merges.\nOther line.\n")},
	}
}

func decode(t *testing.T, b []byte) Result {
	t.Helper()
	var r Result
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestDigestListsIndexFirstThenFrontMatter(t *testing.T) {
	b, err := Recall(fictionalFiles(), Acquisition{}, Request{})
	if err != nil {
		t.Fatal(err)
	}
	r := decode(t, b)
	if len(r.Records) != 4 || r.Records[0].Path != IndexName || !strings.Contains(r.Records[0].Excerpt, "Release hold") {
		t.Fatalf("digest = %+v", r.Records)
	}
	if r.Records[1].Path != "coordinator/DECISIONS.md" || r.Records[2].Name != "release-hold" || r.Records[2].Type != "project" || r.Records[2].Excerpt != "" {
		t.Fatalf("digest order or front matter wrong: %+v", r.Records)
	}
	if !strings.Contains(r.TrustBoundary, "grants no permission") {
		t.Fatal("trust boundary missing")
	}
}

func TestQueryRanksFrontMatterHitsAndExcerptsMatchingLines(t *testing.T) {
	b, err := Recall(fictionalFiles(), Acquisition{}, Request{Query: "release hold?"})
	if err != nil {
		t.Fatal(err)
	}
	r := decode(t, b)
	if strings.Join(r.Terms, ",") != "release,hold" || r.MatchedFiles != 3 {
		t.Fatalf("terms %v matched %d", r.Terms, r.MatchedFiles)
	}
	if r.Records[0].Path != "release-hold.md" || !strings.Contains(r.Records[0].Excerpt, "hold the release") || strings.Contains(r.Records[0].Excerpt, "docs are stale") {
		t.Fatalf("top record = %+v", r.Records[0])
	}
	for _, rec := range r.Records {
		if rec.Path == "zeta-notes.md" {
			t.Fatal("unmatched file selected")
		}
	}
}

func TestResultNeverExceedsMaxBytesAndListsOmitted(t *testing.T) {
	var files []File
	for i := 0; i < 200; i++ {
		files = append(files, File{Path: strings.Repeat("x", 3) + string(rune('a'+i%26)) + "-" + strings.Repeat("y", i%7) + ".md", Content: []byte(strings.Repeat("release <hold> & more\n", 50))})
	}
	for _, max := range []int{MinMaxBytes, 5000, DefaultMaxBytes} {
		b, err := Recall(files, Acquisition{Skipped: 2, Incomplete: "file_limit"}, Request{Query: "release", MaxBytes: max})
		if err != nil {
			t.Fatal(err)
		}
		if len(b) > max+1 {
			t.Fatalf("max %d: got %d bytes", max, len(b))
		}
		r := decode(t, b)
		if r.OmittedCount == 0 || len(r.Records)+r.OmittedCount != 200 || r.Incomplete != "file_limit" || r.SkippedFiles != 2 {
			t.Fatalf("max %d: records %d omitted %d", max, len(r.Records), r.OmittedCount)
		}
	}
}

func TestRefusesBadBudgetAndQuery(t *testing.T) {
	for _, max := range []int{1, MinMaxBytes - 1, MaxMaxBytes + 1} {
		if _, err := Recall(nil, Acquisition{}, Request{MaxBytes: max}); !errors.Is(err, ErrBudget) {
			t.Errorf("max %d: %v", max, err)
		}
	}
	if _, err := Recall(nil, Acquisition{}, Request{Query: strings.Repeat("a", MaxQueryBytes+1)}); !errors.Is(err, ErrQuery) {
		t.Fatal("long query accepted")
	}
	if _, err := Recall(nil, Acquisition{}, Request{Query: "\xff"}); !errors.Is(err, ErrQuery) {
		t.Fatal("invalid UTF-8 query accepted")
	}
}

func TestClipKeepsRuneBoundaries(t *testing.T) {
	s := strings.Repeat("é", 300)
	files := []File{{Path: "a.md", Content: []byte("é match " + s + "\n")}}
	b, err := Recall(files, Acquisition{}, Request{Query: "match"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "\\ufffd") {
		t.Fatal("clip split a rune")
	}
}

func TestOversizedPathsRespectRecallBudget(t *testing.T) {
	acq := Acquisition{Skipped: 1}
	for _, prefix := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		acq.SkipOversized(prefix + strings.Repeat("&", 180) + ".md")
	}
	files := fictionalFiles()
	b, err := Recall(files, acq, Request{MaxBytes: MinMaxBytes})
	if err != nil {
		t.Fatal(err)
	}
	r := decode(t, b)
	if len(b) > MinMaxBytes+1 || len(r.OversizedPaths) >= 8 || len(r.OversizedPaths)+r.OversizedMore != 8 ||
		r.SkippedFiles != 9 || r.OversizedNotice == "" || len(r.Records) != len(files) {
		t.Fatalf("size %d, result %+v", len(b), r)
	}
}
