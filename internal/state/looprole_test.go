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
	dir := t.TempDir()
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
		if err := SaveLoopRole(t.TempDir(), bad, now); !errors.Is(err, ErrLoopRole) {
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
		d := t.TempDir()
		if err := os.WriteFile(filepath.Join(d, LoopRoleName), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if r, err := LoadLoopRole(d); r != nil || !errors.Is(err, ErrLoopRole) {
			t.Fatalf("%s: %+v %v", name, r, err)
		}
	}
	link := t.TempDir()
	if err := os.Symlink(filepath.Join(dir, LoopRoleName), filepath.Join(link, LoopRoleName)); err != nil {
		t.Fatal(err)
	}
	if r, err := LoadLoopRole(link); r != nil || !errors.Is(err, ErrLoopRole) {
		t.Fatalf("a link was followed: %+v %v", r, err)
	}
}
