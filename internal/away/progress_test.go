package away

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBuildProgressBarReleaseListAndHonesty(t *testing.T) {
	t1 := time.Date(2026, 12, 14, 14, 15, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)

	tests := []struct {
		name         string
		in           ProgressInput
		wantSummary  string
		wantVerified int
		wantInst     int
		wantMerged   int
		wantTodo     int
		wantMoved    int
		wantFull     bool
	}{
		{
			name: "release list with mixed stages and moved count",
			in: ProgressInput{
				Release:          "v0.6.0",
				StartLabel:       "14:02",
				IsLooptenderRepo: true,
				RunningCommits:   map[string]bool{"abc1234": true, "def5678": true},
				Items: []ProgressItem{
					{ID: "i1", Label: "Item 1", Stage: StageVerifiedLive, EvidenceWriter: "alice", WriterKind: WriterPerson, Commit: "abc1234"},
					{ID: "i2", Label: "Item 2", Stage: StageVerifiedLive, MovedWhileAway: true, EvidenceWriter: "verifier-lane", WriterKind: WriterAgent, Commit: "def5678", MergedAt: &t1},
					{ID: "i3", Label: "Item 3", Stage: StageInstalled, Commit: "abc1234"},
					{ID: "i4", Label: "Item 4", Stage: StageMerged, MovedWhileAway: true, Commit: "ghi9012", MergedAt: &t2},
					{ID: "i5", Label: "Item 5", Stage: StageMerged, Commit: "jkl3456"},
					{ID: "i6", Label: "Item 6", Stage: StageMerged, MovedWhileAway: true, Commit: "mno7890"},
					{ID: "i7", Label: "Item 7", Stage: StageTodo},
					{ID: "i8", Label: "Item 8", Stage: StageTodo},
					{ID: "i9", Label: "Item 9", Stage: StageTodo},
					{ID: "i10", Label: "Item 10", Stage: StageTodo},
					{ID: "i11", Label: "Item 11", Stage: StageTodo},
				},
			},
			wantSummary:  "6 of 11 v0.6.0 items · +3",
			wantVerified: 2,
			wantInst:     1,
			wantMerged:   3,
			wantTodo:     5,
			wantMoved:    3,
			wantFull:     false,
		},
		{
			name: "release list singular item full only when verified live",
			in: ProgressInput{
				Release: "v0.6.0",
				Items: []ProgressItem{
					{ID: "only", Label: "Only item", Stage: StageVerifiedLive, EvidenceWriter: "alice", WriterKind: WriterPerson},
				},
			},
			wantSummary:  "1 of 1 v0.6.0 item",
			wantVerified: 1,
			wantFull:     true,
		},
		{
			name: "non-looptender repo downgrades installed to merged",
			in: ProgressInput{
				Release:          "v1.0.0",
				IsLooptenderRepo: false,
				RunningCommits:   map[string]bool{"abc1234": true},
				Items: []ProgressItem{
					{ID: "p1", Label: "PR 1", Stage: StageInstalled, Commit: "abc1234"},
				},
			},
			wantSummary: "1 of 1 v1.0.0 item",
			wantMerged:  1,
			wantFull:    false,
		},
		{
			name: "looptender repo downgrades installed when commit not in running build",
			in: ProgressInput{
				Release:          "v0.6.0",
				IsLooptenderRepo: true,
				RunningCommits:   map[string]bool{"other99": true},
				Items: []ProgressItem{
					{ID: "p1", Label: "PR 1", Stage: StageInstalled, Commit: "abc1234"},
				},
			},
			wantSummary: "1 of 1 v0.6.0 item",
			wantMerged:  1,
			wantFull:    false,
		},
		{
			name: "verified live without writer downgrades to installed on looptender running commit",
			in: ProgressInput{
				Release:          "v0.6.0",
				IsLooptenderRepo: true,
				RunningCommits:   map[string]bool{"abc1234": true},
				Items: []ProgressItem{
					{ID: "p1", Label: "PR 1", Stage: StageVerifiedLive, EvidenceWriter: "", Commit: "abc1234"},
				},
			},
			wantSummary: "1 of 1 v0.6.0 item",
			wantInst:    1,
			wantFull:    false,
		},
		{
			name: "verified live without writer downgrades to merged on non-looptender repo",
			in: ProgressInput{
				Release:          "v0.6.0",
				IsLooptenderRepo: false,
				RunningCommits:   map[string]bool{"abc1234": true},
				Items: []ProgressItem{
					{ID: "p1", Label: "PR 1", Stage: StageVerifiedLive, EvidenceWriter: "   ", Commit: "abc1234"},
				},
			},
			wantSummary: "1 of 1 v0.6.0 item",
			wantMerged:  1,
			wantFull:    false,
		},
		{
			name: "shipped PRs mode plural and excludes todo",
			in: ProgressInput{
				StartLabel: "14:02",
				Items: []ProgressItem{
					{ID: "pr-3", Label: "Third", Stage: StageMerged, MovedWhileAway: true, MergedAt: &t2},
					{ID: "pr-1", Label: "First", Stage: StageVerifiedLive, MovedWhileAway: true, EvidenceWriter: "alice", WriterKind: WriterPerson, MergedAt: &t1},
					{ID: "pr-2", Label: "Second", Stage: StageMerged, MovedWhileAway: true, MergedAt: &t1},
					{ID: "pr-todo", Label: "Open", Stage: StageTodo, MovedWhileAway: true},
				},
			},
			wantSummary:  "3 shipped",
			wantVerified: 1,
			wantMerged:   2,
			wantMoved:    3,
			wantFull:     false,
		},
		{
			name: "shipped PRs mode singular",
			in: ProgressInput{
				Items: []ProgressItem{
					{ID: "pr-1", Label: "Only PR", Stage: StageVerifiedLive, MovedWhileAway: true, EvidenceWriter: "ci-bot", WriterKind: WriterAgent},
				},
			},
			wantSummary:  "1 shipped",
			wantVerified: 1,
			wantMoved:    1,
			wantFull:     true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bar := BuildProgressBar(tc.in)
			if bar.SummaryText != tc.wantSummary {
				t.Errorf("SummaryText = %q, want %q", bar.SummaryText, tc.wantSummary)
			}
			if bar.VerifiedLive != tc.wantVerified || bar.Installed != tc.wantInst || bar.Merged != tc.wantMerged || bar.Todo != tc.wantTodo {
				t.Errorf("counts = (%d, %d, %d, %d), want (%d, %d, %d, %d)",
					bar.VerifiedLive, bar.Installed, bar.Merged, bar.Todo,
					tc.wantVerified, tc.wantInst, tc.wantMerged, tc.wantTodo)
			}
			if bar.MovedCount != tc.wantMoved {
				t.Errorf("MovedCount = %d, want %d", bar.MovedCount, tc.wantMoved)
			}
			if bar.Full() != tc.wantFull {
				t.Errorf("Full() = %v, want %v", bar.Full(), tc.wantFull)
			}
			if !strings.Contains(bar.AltText, bar.SummaryText) {
				t.Errorf("AltText %q missing SummaryText %q", bar.AltText, bar.SummaryText)
			}
		})
	}
}

func TestBuildProgressBarAgentWriterLabellingAndOrdering(t *testing.T) {
	tEarly := time.Date(2026, 12, 14, 14, 5, 0, 0, time.UTC)
	tLate := time.Date(2026, 12, 14, 15, 30, 0, 0, time.UTC)
	bar := BuildProgressBar(ProgressInput{
		Items: []ProgressItem{
			{ID: "late", Label: "Late PR", Stage: StageVerifiedLive, EvidenceWriter: "agent: already-prefixed", WriterKind: WriterAgent, MergedAt: &tLate},
			{ID: "early", Label: "Early PR", Stage: StageVerifiedLive, EvidenceWriter: "lane-check", WriterKind: WriterAgent, MergedAt: &tEarly},
		},
	})
	if len(bar.Items) != 2 {
		t.Fatalf("len(Items) = %d, want 2", len(bar.Items))
	}
	if bar.Items[0].ID != "early" || bar.Items[1].ID != "late" {
		t.Fatalf("order = [%s, %s], want [early, late]", bar.Items[0].ID, bar.Items[1].ID)
	}
	if bar.Items[0].EvidenceWriter != "agent: lane-check" {
		t.Errorf("agent writer = %q, want %q", bar.Items[0].EvidenceWriter, "agent: lane-check")
	}
	if bar.Items[1].EvidenceWriter != "agent: already-prefixed" {
		t.Errorf("prefixed agent writer = %q, want %q", bar.Items[1].EvidenceWriter, "agent: already-prefixed")
	}
}

func TestRenderProgressBarSVGAndReducedMotionAndEscaping(t *testing.T) {
	bar := BuildProgressBar(ProgressInput{
		Release:          "v0.6.0",
		StartLabel:       "14:02",
		IsLooptenderRepo: true,
		RunningCommits:   map[string]bool{"c1": true, "c2": true},
		Items: []ProgressItem{
			{ID: "i1", Label: "Pre-away <done>", Stage: StageVerifiedLive, EvidenceWriter: "alice", WriterKind: WriterPerson, Commit: "c1"},
			{ID: "i2", Label: `Moved "inst" & more`, Stage: StageInstalled, MovedWhileAway: true, Commit: "c2"},
			{ID: "i3", Label: "Moved <script>alert(1)</script>", Stage: StageMerged, MovedWhileAway: true, Commit: "c3"},
			{ID: "i4", Label: "Remaining", Stage: StageTodo},
		},
	})

	animSVG := RenderProgressBarSVG(bar, false)
	for _, want := range []string{
		`role="img"`,
		`aria-label="`,
		`id="away-merged-hatch"`,
		`fill="#2563eb"`,
		`fill="#60a5fa"`,
		`fill="url(#away-merged-hatch)"`,
		`fill="#e5e7eb"`,
		`14:02`,
		`1 verified live`,
		`1 installed`,
		`1 merged`,
		`1 to do`,
		`@keyframes away-seg-fill`,
		`animation-duration:360ms`,
		`animation-delay:0ms`,
		`animation-delay:60ms`,
		`@media (prefers-reduced-motion: reduce)`,
		`&lt;script&gt;alert(1)&lt;/script&gt;`,
	} {
		if !strings.Contains(animSVG, want) {
			t.Errorf("animated SVG missing %q\n%s", want, animSVG)
		}
	}
	if strings.Contains(animSVG, "<script>") {
		t.Fatalf("animated SVG contains unescaped script tag: %s", animSVG)
	}
	stripped := strings.ReplaceAll(animSVG, `xmlns="http://www.w3.org/2000/svg"`, "")
	if strings.Contains(stripped, "http://") || strings.Contains(stripped, "https://") {
		t.Fatalf("SVG contains external URL: %s", animSVG)
	}

	staticSVG := RenderProgressBarSVG(bar, true)
	for _, forbid := range []string{"@keyframes", "animation-delay", "away-seg-moved"} {
		if strings.Contains(staticSVG, forbid) {
			t.Errorf("reduced-motion SVG must not contain %q\n%s", forbid, staticSVG)
		}
	}
	if !strings.Contains(staticSVG, `role="img"`) || !strings.Contains(staticSVG, `14:02`) {
		t.Errorf("reduced-motion SVG missing core elements\n%s", staticSVG)
	}
}

func TestRenderProgressBarSVGEmpty(t *testing.T) {
	bar := BuildProgressBar(ProgressInput{})
	svg := RenderProgressBarSVG(bar, true)
	if !strings.Contains(svg, `0 shipped`) || !strings.Contains(svg, `role="img"`) {
		t.Fatalf("unexpected empty SVG: %s", svg)
	}
}

func TestSaveAndLoadProgressRecord(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "away")
	since := time.Date(2026, 12, 14, 14, 2, 0, 0, time.UTC)
	rec := ProgressRecord{
		AwayID:           "aw-1a2b",
		Release:          "v0.6.0",
		IsLooptenderRepo: true,
		RunningCommits:   []string{"abc1234"},
		Items: []ProgressItem{
			{ID: "p1", Label: "Feature A", Stage: StageInstalled, MovedWhileAway: true, Commit: "abc1234"},
			{ID: "p2", Label: "Feature B", Stage: StageTodo},
		},
	}
	if err := SaveProgress(dir, rec); err != nil {
		t.Fatalf("SaveProgress: %v", err)
	}
	got, err := LoadProgress(dir, "aw-1a2b")
	if err != nil || got == nil {
		t.Fatalf("LoadProgress = %v, %v", got, err)
	}
	bar := BuildProgressFromRecord(*got, since)
	if bar == nil || bar.Installed != 1 || bar.Todo != 1 || bar.MovedCount != 1 {
		t.Fatalf("bar = %+v", bar)
	}
	mismatch, err := LoadProgress(dir, "aw-9999")
	if err != nil || mismatch != nil {
		t.Fatalf("mismatched awayID should return nil, nil; got %+v, %v", mismatch, err)
	}
	if err := os.WriteFile(filepath.Join(dir, ProgressName), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadProgress(dir, "aw-1a2b"); err != ErrUnreadable {
		t.Fatalf("corrupt progress file err = %v, want ErrUnreadable", err)
	}
}
