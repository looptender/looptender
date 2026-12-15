package state

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoopRoleRecord(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	dir := realTempDir(t)
	if r, err := LoadLoopRole(dir); r != nil || err != nil {
		t.Fatalf("missing file: %+v %v", r, err)
	}
	if err := SaveLoopRole(dir, LoopRole{Role: RoleCoordinator, Project: "Example Notes", Number: 2}, now); err != nil {
		t.Fatal(err)
	}
	r, err := LoadLoopRole(dir)
	if err != nil || r == nil || r.Role != RoleCoordinator || r.Project != "Example Notes" || r.Number != 2 || r.Version != 1 || !r.At.Equal(now) {
		t.Fatalf("round trip: %+v %v", r, err)
	}
	if err := SaveLoopRole(dir, LoopRole{Role: RoleCoordinator}, now); err != nil {
		t.Fatalf("a role with no name: %v", err)
	}
	for _, bad := range []LoopRole{{Role: "lead"}, {Role: RoleCoordinator, Project: "Example Notes"}, {Role: RoleCoordinator, Number: 2}, {Role: RoleCoordinator, Project: "Example\nNotes", Number: 1}, {Role: RoleCoordinator, Project: "Example Notes", Number: 1000}} {
		if err := SaveLoopRole(realTempDir(t), bad, now); !errors.Is(err, ErrLoopRole) {
			t.Fatalf("saved %+v: %v", bad, err)
		}
	}
	for name, body := range map[string]string{
		"unknown version": `{"version":2,"role":"coordinator","at":"2026-12-15T12:00:00Z"}`,
		"unknown field":   `{"version":1,"role":"coordinator","provider":"codex","at":"2026-12-15T12:00:00Z"}`,
		"unknown role":    `{"version":1,"role":"lead","at":"2026-12-15T12:00:00Z"}`,
		"no time":         `{"version":1,"role":"coordinator"}`,
		"not json":        `role: coordinator`,
		"two values":      `{"version":1,"role":"task","at":"2026-12-15T12:00:00Z"}{}`,
		"too large":       `{"version":1,"role":"task","project":"` + strings.Repeat("x", 5000) + `","at":"2026-12-15T12:00:00Z"}`,
	} {
		d := realTempDir(t)
		if err := os.WriteFile(filepath.Join(d, LoopRoleName), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if r, err := LoadLoopRole(d); r != nil || !errors.Is(err, ErrLoopRole) {
			t.Fatalf("%s: %+v %v", name, r, err)
		}
	}
	link := realTempDir(t)
	if err := os.Symlink(filepath.Join(dir, LoopRoleName), filepath.Join(link, LoopRoleName)); err != nil {
		t.Fatal(err)
	}
	if r, err := LoadLoopRole(link); r != nil || !errors.Is(err, ErrLoopRole) {
		t.Fatalf("a linked file was followed: %+v %v", r, err)
	}
	if err := SaveLoopRole(link, LoopRole{Role: RoleTask}, now); !errors.Is(err, ErrLoopRole) {
		t.Fatalf("a linked file was replaced: %v", err)
	}
}

func realTempDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestLoopRoleIsOnlyReadAndWrittenInsideTheStateFolder(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	outside := realTempDir(t)
	if err := SaveLoopRole(outside, LoopRole{Role: RoleCoordinator, Project: "Example Notes", Number: 1}, now); err != nil {
		t.Fatal(err)
	}
	base := realTempDir(t)
	linkedState := filepath.Join(base, "state")
	if err := os.Symlink(outside, linkedState); err != nil {
		t.Fatal(err)
	}
	if r, err := LoadLoopRole(linkedState); r != nil || !errors.Is(err, ErrLoopRole) {
		t.Fatalf("read through a linked state folder: %+v %v", r, err)
	}
	if err := SaveLoopRole(linkedState, LoopRole{Role: RoleTask}, now); !errors.Is(err, ErrLoopRole) {
		t.Fatalf("wrote through a linked state folder: %v", err)
	}
	linkedParent := filepath.Join(base, "loop")
	if err := os.Symlink(filepath.Dir(outside), linkedParent); err != nil {
		t.Fatal(err)
	}
	through := filepath.Join(linkedParent, filepath.Base(outside))
	if r, err := LoadLoopRole(through); r != nil || !errors.Is(err, ErrLoopRole) {
		t.Fatalf("read through a linked parent: %+v %v", r, err)
	}
	if err := SaveLoopRole(through, LoopRole{Role: RoleTask}, now); !errors.Is(err, ErrLoopRole) {
		t.Fatalf("wrote through a linked parent: %v", err)
	}
	if r, err := LoadLoopRole(outside); err != nil || r == nil || r.Role != RoleCoordinator {
		t.Fatalf("the outside record changed: %+v %v", r, err)
	}
	if r, err := LoadLoopRole("relative/state"); r != nil || !errors.Is(err, ErrLoopRole) {
		t.Fatalf("a relative folder: %+v %v", r, err)
	}
	if r, err := LoadLoopRole(filepath.Join(base, "missing")); r != nil || err != nil {
		t.Fatalf("a missing state folder is role unknown without an error: %+v %v", r, err)
	}
	if _, err := os.Lstat(filepath.Join(base, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reading created the state folder: %v", err)
	}
	if err := SaveLoopRole(filepath.Join(base, "missing"), LoopRole{Role: RoleTask}, now); err != nil {
		t.Fatalf("saving into a new state folder: %v", err)
	}
	if r, err := LoadLoopRole(filepath.Join(base, "missing")); err != nil || r == nil || r.Role != RoleTask {
		t.Fatalf("the new state folder: %+v %v", r, err)
	}
}
