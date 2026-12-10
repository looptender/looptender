package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func TestTickAccountReserve(t *testing.T) {
	root := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	dir := filepath.Join(root, "accounts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	dirA := filepath.Join(root, "claude-a")
	workDir := filepath.Join(root, "work")
	cliA := filepath.Join(root, "claude-cli")
	for _, d := range []string{dirA, workDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(cliA, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	prev := usageWatchAccountsDir
	usageWatchAccountsDir = dir
	t.Cleanup(func() { usageWatchAccountsDir = prev })

	missingID := "0123456789abcdef0123456789abcdef"
	if pct, ok := tickAccountReserve("not-a-valid-id"); ok || pct != 0 {
		t.Fatalf("invalid id = (%d, %v), want (0, false)", pct, ok)
	}
	if pct, ok := tickAccountReserve(missingID); ok || pct != 0 {
		t.Fatalf("missing file = (%d, %v), want (0, false)", pct, ok)
	}

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var id string
	err := accounts.Update(dir, func(f *accounts.File) error {
		e := accounts.NewEntry(*f, accounts.Entry{
			Label:     "example-claude",
			Provider:  "claude-code",
			Mode:      "explicit_directory",
			Directory: dirA,
			CLI:       cliA,
			Workdir:   workDir,
		}, "person", now, []string{"HOME=/example"})
		f.Entries = append(f.Entries, e)
		id = e.ID
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	who := accounts.ReserveChanger{By: "example-person", Caller: "person", Via: "command"}
	if _, _, err := accounts.SetReserve(dir, id, 25, true, who, now); err != nil {
		t.Fatal(err)
	}
	if pct, ok := tickAccountReserve(id); !ok || pct != 25 {
		t.Fatalf("tickAccountReserve() = (%d, %v), want (25, true)", pct, ok)
	}

	if _, _, err := accounts.SetReserve(dir, id, 0, true, who, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if pct, ok := tickAccountReserve(id); ok || pct != 0 {
		t.Fatalf("zero reserve = (%d, %v), want (0, false)", pct, ok)
	}

	if err := os.WriteFile(filepath.Join(dir, accounts.ReservesFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if pct, ok := tickAccountReserve(id); ok || pct != 0 {
		t.Fatalf("corrupt file = (%d, %v), want (0, false)", pct, ok)
	}
}
