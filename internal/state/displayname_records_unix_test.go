//go:build unix

package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNameRecordsNeverFollowALinkAndStayInTheFolderTheyPinned(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(base, "example", "state")
	outside := filepath.Join(base, "outside", "state")
	for _, d := range []string{real, outside} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(base, "linked")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if recs, err := OpenNameRecords(link); err == nil {
		recs.Close()
		t.Fatal("a state folder reached through a link was opened")
	}
	if recs, err := ReadNameRecords(filepath.Join(link, ".")); err == nil {
		recs.Close()
		t.Fatal("a state folder reached through a link was read")
	}
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	recs, err := OpenNameRecords(real)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(real, real+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, real); err != nil {
		t.Fatal(err)
	}
	p, err := recs.Rename(nil, "Example · Coordinator (Claude Code)", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := recs.Undo(p); err != nil {
		t.Fatal(err)
	}
	recs.Close()
	for _, name := range []string{DisplayNameName, DisplayNamePreviousName, DisplayNameLockName} {
		if _, err := os.Lstat(filepath.Join(outside, name)); !os.IsNotExist(err) {
			t.Fatalf("%s followed the swapped link: %v", name, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(real+".moved", DisplayNameLockName)); err != nil {
		t.Fatalf("the records did not stay in the pinned folder: %v", err)
	}
}

func TestARenameIsRefusedWithoutTheLockAndAFailedNameWriteKeepsTheEarlierUndo(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	read, err := ReadNameRecords(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := read.Rename(nil, "Example · Coordinator (Claude Code)", now); err == nil {
		t.Fatal("a rename without the lock was written")
	}
	read.Close()
	recs, err := OpenNameRecords(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer recs.Close()
	first, err := recs.Rename(nil, "Example · Coordinator (Claude Code)", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, DisplayNameName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, DisplayNameName), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := recs.Rename(&DisplayName{Version: 1, Name: "Example · Coordinator (Claude Code)", Source: DisplayNameSet, At: now}, "Example · Coordinator (Codex)", now.Add(time.Minute)); err == nil {
		t.Fatal("a rename whose name write failed reported success")
	}
	kept, err := recs.Previous()
	if err != nil || kept == nil || kept.ID != first.ID {
		t.Fatalf("a failed rename replaced the earlier undo: %+v %v", kept, err)
	}
}

func TestAnOrdinaryNameWriteWaitsForARenameOrUndoInProgress(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	recs, err := OpenNameRecords(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := recs.Rename(nil, "Example · Coordinator (Claude Code)", now)
	if err != nil {
		t.Fatal(err)
	}
	dn, err := recs.DisplayName()
	if err != nil || !p.Current(dn) {
		t.Fatalf("rename not current: %+v %v", dn, err)
	}
	done := make(chan error, 1)
	go func() { done <- SaveDisplayName(dir, "Example manual", DisplayNameSet, now.Add(time.Minute)) }()
	select {
	case err := <-done:
		t.Fatalf("an ordinary name write did not wait for the held lock: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := recs.Undo(p); err != nil {
		t.Fatal(err)
	}
	recs.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	got, err := LoadDisplayName(dir)
	if err != nil || got == nil || got.Name != "Example manual" {
		t.Fatalf("the manual name was lost: %+v %v", got, err)
	}
}

func TestTheAutomaticTitleNameIsWrittenOnlyWhenNoneExistsUnderTheLock(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	recs, err := OpenNameRecords(dir)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- NoteThreadTitle(dir, "thr_example1", "Example title", nil, now) }()
	time.Sleep(300 * time.Millisecond)
	if _, err := recs.Rename(nil, "Example · Coordinator (Claude Code)", now); err != nil {
		t.Fatal(err)
	}
	recs.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	got, err := LoadDisplayName(dir)
	if err != nil || got == nil || got.Name != "Example · Coordinator (Claude Code)" {
		t.Fatalf("the automatic title replaced the rename: %+v %v", got, err)
	}
}

func TestAnUnchangedObservationTakesNoLockAndTheAutomaticNameNeverWritesIntoACheckout(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	seeded := filepath.Join(base, "seeded")
	if err := os.MkdirAll(seeded, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := NoteThreadTitle(seeded, "thr_example1", "Example title", nil, now); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(seeded, DisplayNameLockName)); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(base, "empty")
	for _, d := range []string{filepath.Join(seeded, ".git"), filepath.Join(empty, ".git")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, target := range []string{seeded, empty} {
		link := target + "-link"
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if err := NoteThreadTitle(link, "thr_example1", "Example title", nil, now); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(filepath.Join(target, DisplayNameLockName)); !os.IsNotExist(err) {
			t.Fatalf("an observation created the name lock inside a checkout at %s: %v", target, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(empty, DisplayNameName)); !os.IsNotExist(err) {
		t.Fatalf("the automatic name was written inside a checkout: %v", err)
	}
	plain := filepath.Join(base, "plain")
	if err := SaveDisplayName(plain, "Example · Coordinator (Codex)", DisplayNameSet, now); err != nil {
		t.Fatal(err)
	}
	recs, err := OpenNameRecords(plain)
	if err != nil {
		t.Fatal(err)
	}
	defer recs.Close()
	start := time.Now()
	if err := NoteThreadTitle(plain, "thr_example1", "Example title", nil, now); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("an observation with a name already recorded waited %v for the lock", waited)
	}
}
