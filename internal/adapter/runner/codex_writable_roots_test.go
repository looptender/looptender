package runner

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestCodexWritableRootsAndNetworkOnEveryTurn(t *testing.T) {
	_, set, ok := Resolve(config.Agent{Adapter: "codex", Codex: &config.Codex{CLI: "codex", Sandbox: "workspace-write", WritableRoots: []string{"/example/notes", "/example/briefs"}, NetworkAccess: true}})
	if !ok {
		t.Fatal("codex not resolved")
	}
	want := `-c sandbox_workspace_write.writable_roots=["/example/notes","/example/briefs"] -c sandbox_workspace_write.network_access=true`
	for _, session := range []string{"", "example-session"} {
		if got := strings.Join(codexArgv(set, session), " "); !strings.Contains(got, want) {
			t.Fatalf("session %q: %s", session, got)
		}
	}
}
