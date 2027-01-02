//go:build darwin || linux

package legacyretire

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSourceEvidenceExpandsHomePathsAsTheLoaderDoes(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	write := func(name, body string) string {
		p := filepath.Join(home, name)
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("routes.yaml", "fictional\n")
	cfg := write("loop.yaml", "version: 1\nloop:\n  name: example-loop\n  state_dir: ~/state\n  fallbacks: ~/routes.yaml\n  adapter: bb\n  provider: codex\n  bb: {thread: thr_example, cli: /fictional/absent-bb}\n  prompt: Continue the fictional loop.\n")
	sources, err := sourceEvidence(Selection{ConfigPath: cfg, StatePath: filepath.Join(home, "state")})
	if err != nil || len(sources) != 2 || sources[1].Path != filepath.Join(home, "routes.yaml") {
		t.Fatalf("sources %v, error %v", sources, err)
	}
}
