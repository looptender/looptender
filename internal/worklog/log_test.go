package worklog

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestStoreAppendReadPendingAndPermissions(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 8, 4, 0, 0, 0, time.UTC)
	store := NewStore(dir, func() time.Time { return now })

	ev1, err := store.Append(Event{
		Provider: "acp",
		Kind:     KindAssistantMessage,
		Text:     "Using token sk-ant-secretvalue1234567890 and Bearer mysecrettokenvalue123",
	})
	if err != nil {
		t.Fatalf("append 1: %v", err)
	}
	if ev1.Version != Version || ev1.Seq != 1 {
		t.Fatalf("ev1 metadata: %+v", ev1)
	}
	if strings.Contains(ev1.Text, "sk-ant-") || strings.Contains(ev1.Text, "mysecrettokenvalue123") {
		t.Fatalf("secret not redacted: %q", ev1.Text)
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(store.Path())
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 permissions, got %o", st.Mode().Perm())
		}
	}

	ev2, err := store.Append(Event{
		Provider:   "acp",
		Kind:       KindPermissionRequested,
		RequestID:  "req-1",
		ToolCallID: "tc-1",
		ToolName:   "run_shell",
		ToolKind:   "execute",
		Summary:    "execute: rm -rf tmp\nsecond line",
		Risk:       RiskElevated,
		Options: []PermissionOption{
			{ID: "allow_once", Name: "Allow once", Kind: "allow_once"},
			{ID: "reject_once", Name: "Reject", Kind: "reject_once"},
		},
	})
	if err != nil {
		t.Fatalf("append 2: %v", err)
	}
	if ev2.Seq != 2 || ev2.Digest == "" || strings.Contains(ev2.Summary, "\n") {
		t.Fatalf("ev2: %+v", ev2)
	}

	page, err := store.Read(0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if page.Version != Version || len(page.Events) != 1 || !page.HasMore || page.LastSeq != 2 || len(page.Pending) != 1 {
		t.Fatalf("page 1: %+v", page)
	}
	if page.Pending[0].RequestID != "req-1" || page.Pending[0].Risk != RiskElevated || page.Pending[0].Digest != ev2.Digest {
		t.Fatalf("pending: %+v", page.Pending[0])
	}

	item, ok, err := store.PendingByID("req-1")
	if err != nil || !ok || item.Digest != ev2.Digest {
		t.Fatalf("PendingByID: ok=%v err=%v item=%+v", ok, err, item)
	}

	act, resolved, err := store.RecordAction(ActionRecord{
		Action:    ActionApprove,
		RequestID: "req-1",
		OptionID:  "allow_once",
		Digest:    item.Digest,
		Origin:    "studio_remote",
		Device:    "Example phone",
	}, &Event{
		Provider:  "acp",
		Kind:      KindPermissionResolved,
		RequestID: "req-1",
		Decision:  DecisionApprove,
		OptionID:  "allow_once",
		By:        "remote",
	})
	if err != nil {
		t.Fatalf("RecordAction: %v", err)
	}
	if act.Seq != 1 || resolved == nil || resolved.Seq != 3 {
		t.Fatalf("record action: act=%+v ev=%+v", act, resolved)
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(store.ActionsPath())
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("actions mode: %o", st.Mode().Perm())
		}
	}

	page2, err := store.Read(1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page2.Events) != 2 || page2.HasMore || len(page2.Pending) != 0 {
		t.Fatalf("page 2 after resolve: %+v", page2)
	}
}

func TestStoreRefusesSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test requires unix permissions")
	}
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.jsonl")
	if err := os.WriteFile(outside, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, FileName)); err != nil {
		t.Fatal(err)
	}
	store := NewStore(dir, time.Now)
	if _, err := store.Read(0, 10); err == nil {
		t.Fatal("expected symlink read refusal")
	}
	if _, err := store.Append(Event{Provider: "acp", Kind: KindTurnStarted}); err == nil {
		t.Fatal("expected symlink append refusal")
	}
}
