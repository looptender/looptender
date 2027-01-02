package loopcontext

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestPermissionsListAntigravitySandboxAndAddedFolders(t *testing.T) {
	a := config.Agent{Adapter: "antigravity", Antigravity: &config.Antigravity{Workdir: "/srv/example", Sandbox: true, AddDirs: []string{"/srv/extra"}}}
	v := Build(Input{TargetAgent: &a})
	p := v.Permissions
	if !strings.HasPrefix(p.Sandbox, "on") || !strings.Contains(p.Sandbox, "/srv/extra") || p.SandboxSource != "antigravity.sandbox" {
		t.Fatalf("permissions %+v", p)
	}
	a.Antigravity.Mode = "accept-edits"
	v = Build(Input{TargetAgent: &a})
	if p := v.Permissions; p.PermissionMode != "accept-edits" || p.PermissionModeSource != "antigravity.mode" || p.SandboxSource != "antigravity.sandbox" {
		t.Fatalf("with a mode: %+v", p)
	}
}
