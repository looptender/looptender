package workcheckpoint

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/workdiff"
	"github.com/looptender/looptender/internal/worklog"
)

func TestCheckTurnBoundaryCases(t *testing.T) {
	now := time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		laneState string
		events    []worklog.Event
		pending   []worklog.PendingItem
		wantClean bool
		wantWhy   string
	}{
		{
			name:      "running with empty events is mid-turn",
			laneState: "running",
			wantClean: false,
			wantWhy:   "mid_turn",
		},
		{
			name:      "running with turn started only is mid-turn",
			laneState: "running",
			events: []worklog.Event{
				{Seq: 1, At: now, Kind: worklog.KindTurnStarted},
			},
			wantClean: false,
			wantWhy:   "mid_turn",
		},
		{
			name:      "open tool call is mid-tool-call",
			laneState: "settled",
			events: []worklog.Event{
				{Seq: 1, At: now, Kind: worklog.KindTurnStarted},
				{Seq: 2, At: now, Kind: worklog.KindToolCall, ToolCallID: "tc-1", ToolName: "bash"},
			},
			wantClean: false,
			wantWhy:   "mid_tool_call",
		},
		{
			name:      "assistant delta after turn ended is mid-turn",
			laneState: "running",
			events: []worklog.Event{
				{Seq: 1, At: now, Kind: worklog.KindTurnStarted},
				{Seq: 2, At: now, Kind: worklog.KindTurnEnded, StopReason: "end_turn"},
				{Seq: 3, At: now, Kind: worklog.KindAssistantDelta, Text: "working"},
			},
			wantClean: false,
			wantWhy:   "mid_turn",
		},
		{
			name:      "pending permission refuses checkpoint",
			laneState: "running",
			events: []worklog.Event{
				{Seq: 1, At: now, Kind: worklog.KindTurnStarted},
				{Seq: 2, At: now, Kind: worklog.KindTurnEnded, StopReason: "end_turn"},
			},
			pending: []worklog.PendingItem{
				{RequestID: "req-1", Kind: worklog.KindPermissionRequested, Risk: worklog.RiskElevated},
			},
			wantClean: false,
			wantWhy:   "pending_request",
		},
		{
			name:      "unknown lane state refuses checkpoint",
			laneState: "unknown",
			wantClean: false,
			wantWhy:   "unknown_state",
		},
		{
			name:      "running lane after interrupted turn is clean boundary",
			laneState: "running",
			events: []worklog.Event{
				{Seq: 1, At: now, Kind: worklog.KindTurnStarted},
				{Seq: 2, At: now, Kind: worklog.KindToolCall, ToolCallID: "tc-1"},
				{Seq: 3, At: now, Kind: worklog.KindTurnEnded, StopReason: "interrupted"},
			},
			wantClean: true,
		},
		{
			name:      "settled lane with no events is clean boundary",
			laneState: "settled",
			wantClean: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CheckTurnBoundary(tc.laneState, tc.events, tc.pending)
			if got.Clean != tc.wantClean {
				t.Fatalf("Clean=%v, want %v (reason=%q msg=%q)", got.Clean, tc.wantClean, got.Reason, got.Message)
			}
			if !tc.wantClean && got.Reason != tc.wantWhy {
				t.Fatalf("Reason=%q, want %q", got.Reason, tc.wantWhy)
			}
		})
	}
}

func TestBuildPacketBoundsRedactionAndDeclinedRefusal(t *testing.T) {
	now := time.Date(2026, 12, 9, 3, 15, 0, 0, time.UTC)

	if _, err := Build(BuildInput{
		Now:        now,
		Loop:       "l000000000001",
		Lane:       "slice-3",
		LaneState:  "error",
		ErrorClass: "refused",
	}); !errors.Is(err, ErrDeclinedLane) {
		t.Fatalf("expected ErrDeclinedLane for refused lane, got %v", err)
	}

	if _, err := Build(BuildInput{
		Now:        now,
		Loop:       "l000000000001",
		Lane:       "slice-3",
		LaneState:  "error",
		ErrorClass: "restricted",
	}); !errors.Is(err, ErrDeclinedLane) {
		t.Fatalf("expected ErrDeclinedLane for restricted lane, got %v", err)
	}

	events := make([]worklog.Event, 0, 20)
	for i := 1; i <= 18; i++ {
		events = append(events, worklog.Event{
			Seq:  int64(i),
			At:   now.Add(time.Duration(i) * time.Second),
			Kind: worklog.KindAssistantMessage,
			Text: "step with secret sk-ant-secretvalue1234567890",
		})
	}
	events = append(events, worklog.Event{
		Seq:        19,
		At:         now.Add(20 * time.Second),
		Kind:       worklog.KindTurnEnded,
		StopReason: "end_turn",
	})

	files := make([]workdiff.FileStat, 0, 50)
	for i := 0; i < 50; i++ {
		files = append(files, workdiff.FileStat{Path: "file.go", Status: "M", Additions: 2, Deletions: 1})
	}

	pkt, err := Build(BuildInput{
		Now:       now,
		Loop:      "l000000000001",
		Lane:      "slice-3",
		LaneState: "running",
		Source: RouteSummary{
			Route:        "claude-a",
			Provider:     "claude-code",
			Model:        "claude-sonnet-5",
			AccountLabel: "Example A",
		},
		Destination: RouteSummary{
			Route:        "claude-b",
			Source:       "loop",
			Provider:     "claude-code",
			Model:        "claude-sonnet-5",
			AccountLabel: "Example B",
		},
		Note:   "Continue tests; token Bearer abcdef1234567890 must be redacted",
		Events: events,
		Diff: &workdiff.Result{
			Branch:         "lt/slice-3",
			Base:           "origin/main",
			Ahead:          2,
			Dirty:          true,
			UnstagedFiles:  1,
			Files:          files,
			OmittedFiles:   3,
		},
		Cortex: CortexPointer{
			Configured: true,
			Project:    "example-project",
		},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.HasPrefix(pkt.ID, "chk-") || !strings.HasPrefix(pkt.Digest, "sha256:") {
		t.Fatalf("bad id/digest: %q %q", pkt.ID, pkt.Digest)
	}
	if len(pkt.RecentEvents) != MaxRecentEvents {
		t.Fatalf("RecentEvents len=%d, want %d", len(pkt.RecentEvents), MaxRecentEvents)
	}
	if len(pkt.Diff.Files) != MaxDiffFiles || pkt.Diff.OmittedFiles != 13 {
		t.Fatalf("Diff files len=%d omitted=%d", len(pkt.Diff.Files), pkt.Diff.OmittedFiles)
	}
	if !pkt.Cortex.Configured || pkt.Cortex.IndexFile != "MEMORY.md" {
		t.Fatalf("Cortex pointer: %+v", pkt.Cortex)
	}
	if len(pkt.CarryOver) < 5 {
		t.Fatalf("CarryOver too short: %+v", pkt.CarryOver)
	}
	for _, secret := range []string{"sk-ant-secretvalue1234567890", "abcdef1234567890"} {
		if strings.Contains(pkt.SummaryText, secret) || strings.Contains(pkt.Note, secret) {
			t.Fatalf("secret leaked in packet: %s", secret)
		}
	}
}

func TestStoreAtomic0600SymlinkRefusalAndRace(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 9, 3, 30, 0, 0, time.UTC)
	store := NewStore(dir, func() time.Time { return now })

	pkt, err := Build(BuildInput{
		Now:       now,
		Loop:      "l000000000001",
		Lane:      "slice-3",
		LaneState: "settled",
		Destination: RouteSummary{
			Route: "claude-b",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := store.Append(Record{
				Loop:   "l000000000001",
				Lane:   "slice-3",
				Origin: "local",
				Packet: pkt,
			}); err != nil {
				t.Errorf("concurrent append: %v", err)
			}
		}()
	}
	wg.Wait()

	recs, err := store.ReadAll()
	if err != nil || len(recs) != 6 {
		t.Fatalf("ReadAll: err=%v len=%d", err, len(recs))
	}
	updated, err := store.UpdateOutcome(recs[len(recs)-1].Seq, StatusHandedOff, "slice-3-cont")
	if err != nil || updated.Status != StatusHandedOff || updated.SuccessorLaneID != "slice-3-cont" {
		t.Fatalf("UpdateOutcome: err=%v rec=%+v", err, updated)
	}
	latest, ok, err := store.Latest()
	if err != nil || !ok || latest.Status != StatusHandedOff {
		t.Fatalf("Latest: err=%v ok=%v rec=%+v", err, ok, latest)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(store.Path())
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("checkpoint file mode=%o, want 0600", fi.Mode().Perm())
		}
	}

	symDir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.jsonl")
	if err := os.WriteFile(outside, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(symDir, FileName)); err != nil {
		t.Fatal(err)
	}
	symStore := NewStore(symDir, func() time.Time { return now })
	if _, err := symStore.ReadAll(); !errors.Is(err, ErrSymlink) {
		t.Fatalf("expected ErrSymlink, got %v", err)
	}
}
