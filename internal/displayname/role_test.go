package displayname

import (
	"testing"

	"github.com/looptender/looptender/internal/state"
)

func TestWithRoleShowsTheCurrentProvider(t *testing.T) {
	coordinator := &state.LoopRole{Role: state.RoleCoordinator, Project: "Example Notes", Number: 1}
	second := &state.LoopRole{Role: state.RoleCoordinator, Project: "Example Notes", Number: 2}
	for _, tc := range []struct {
		name, label, source, provider string
		role                          *state.LoopRole
		want                          string
	}{
		{"moved to Codex", "Example Notes · Coordinator (Claude Code)", state.DisplayNameSet, "codex", coordinator, "Example Notes · Coordinator (Codex)"},
		{"same provider", "Example Notes · Coordinator (Codex)", state.DisplayNameSet, "codex", coordinator, "Example Notes · Coordinator (Codex)"},
		{"second coordinator keeps its number", "Example Notes · Coordinator 2 (Codex)", state.DisplayNameSet, "claude-code", second, "Example Notes · Coordinator 2 (Claude Code)"},
		{"inherited name", "Example Notes · Coordinator (Codex)", state.DisplayNameInherited, "acp-antigravity", coordinator, "Example Notes · Coordinator (Antigravity)"},
		{"spelling differs only loosely", "example-notes · Coordinator (Codex)", state.DisplayNameSet, "claude-code", coordinator, "Example Notes · Coordinator (Claude Code)"},
		{"no role record", "Example Notes · Coordinator (Codex)", state.DisplayNameSet, "claude-code", nil, "Example Notes · Coordinator (Codex)"},
		{"a task", "Example Notes · Coordinator (Codex)", state.DisplayNameSet, "claude-code", &state.LoopRole{Role: state.RoleTask}, "Example Notes · Coordinator (Codex)"},
		{"role without a name", "Example Notes · Coordinator (Codex)", state.DisplayNameSet, "claude-code", &state.LoopRole{Role: state.RoleCoordinator}, "Example Notes · Coordinator (Codex)"},
		{"provider unknown", "Example Notes · Coordinator (Codex)", state.DisplayNameSet, "", coordinator, "Example Notes · Coordinator (Codex)"},
		{"renamed by a person", "Field notes lead", state.DisplayNameSet, "claude-code", coordinator, "Field notes lead"},
		{"another project", "Harbor Docs · Coordinator (Codex)", state.DisplayNameSet, "claude-code", coordinator, "Harbor Docs · Coordinator (Codex)"},
		{"another number", "Example Notes · Coordinator 3 (Codex)", state.DisplayNameSet, "claude-code", coordinator, "Example Notes · Coordinator 3 (Codex)"},
		{"a thread title", "Example Notes · Coordinator (Codex)", state.DisplayNameThreadTitle, "claude-code", coordinator, "Example Notes · Coordinator (Codex)"},
		{"the slug", "example-notes-coordinator", "slug", "claude-code", coordinator, "example-notes-coordinator"},
	} {
		if got := WithRole(tc.label, tc.source, tc.role, tc.provider); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
