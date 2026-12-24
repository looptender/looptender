package nativelane

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTheLaneRouteCheckGivesTheAnswerSpawnGives(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tc := range []struct {
		name, folder, provider string
		git, codex, accepted   bool
	}{
		{"Claude Code lane on Claude Code lanes", "example", "claude-code", false, false, true},
		{"Codex lane on Claude Code lanes", "example", "claude-code", false, true, false},
		{"Claude Code lane on Codex lanes", "example", "codex", false, false, false},
		{"Codex lane on Codex lanes", "example", "codex", false, true, true},
		{"Claude Code lane with lane Git", "example", "codex", true, false, false},
		{"lane Git in a folder a profile cannot name", "example[1]", "codex", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), tc.folder)
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := EnableWith(dir, 2, 3, tc.provider, GitOptions{On: tc.git}); err != nil {
				t.Fatal(err)
			}
			r := spawnRequest(t, dir, "docs")
			if tc.codex {
				r = codexRequest(t, dir, "docs")
			}
			f, _, err := Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			checked := f.CheckLaneRoute(dir, r.Agent)
			spawn := &fakeSpawn{}
			_, started := Spawn(context.Background(), r, spawn.deps(now))
			if (checked == nil) != tc.accepted || (started == nil) != tc.accepted {
				t.Fatalf("check %v, spawn %v, want accepted %v", checked, started, tc.accepted)
			}
			if checked != nil && checked.Error() != started.Error() {
				t.Errorf("check says %q, spawn says %q", checked, started)
			}
		})
	}
}
