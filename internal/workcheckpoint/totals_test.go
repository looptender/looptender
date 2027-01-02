package workcheckpoint

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/workdiff"
)

func TestDiffTotalsIncludeFilesLeftOutOfTheList(t *testing.T) {
	files := make([]workdiff.FileStat, MaxDiffFiles+10)
	for i := range files {
		files[i] = workdiff.FileStat{Path: "example.go", Status: "M", Additions: 2, Deletions: 1}
	}
	got := summarizeDiff(&workdiff.Result{Files: files}, "", "", "")
	if got.Additions != 100 || got.Deletions != 50 {
		t.Fatalf("totals +%d/-%d, want +100/-50", got.Additions, got.Deletions)
	}
	line := strings.Join(buildCarryOver(Packet{Diff: got}), "\n")
	if !strings.Contains(line, "50 files, +100/-50") {
		t.Fatalf("carry over: %s", line)
	}
}
