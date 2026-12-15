package config

import (
	"fmt"
	"strings"
	"testing"
)

func seventeenRoots() string {
	roots := make([]string, 17)
	for i := range roots {
		roots[i] = fmt.Sprintf("/fictional/root-%d", i)
	}
	return strings.Join(roots, ", ")
}

func TestCodexSixteenWritableRootsAreAllowed(t *testing.T) {
	base := strings.Replace(strings.Replace(valid, "adapter: bb", "adapter: codex", 1), "  bb:\n    thread: thr_example123\n", "  codex:\n    workdir: /fictional/example-app\n    sandbox: workspace-write\n    writable_roots: ["+strings.Join(strings.Split(seventeenRoots(), ", ")[:16], ", ")+"]\n", 1)
	if _, err := Parse([]byte(base)); err != nil {
		t.Fatal(err)
	}
}

func TestCodexWritableRootsAndNetwork(t *testing.T) {
	base := strings.Replace(strings.Replace(valid, "adapter: bb", "adapter: codex", 1), "  bb:\n    thread: thr_example123\n", "  codex:\n    workdir: /fictional/example-app\n", 1)
	for name, c := range map[string]struct{ extra, want string }{
		"workspace-write with roots and network": {"    sandbox: workspace-write\n    writable_roots: [/fictional/example-notes, /fictional/briefs]\n    network_access: true\n", ""},
		"roots without a sandbox":                {"    writable_roots: [/fictional/example-notes]\n", "need codex.sandbox: workspace-write"},
		"network on a read-only sandbox":         {"    sandbox: read-only\n    network_access: true\n", "need codex.sandbox: workspace-write"},
		"a relative root":                        {"    sandbox: workspace-write\n    writable_roots: [example-notes]\n", "must be an absolute path"},
		"an unclean root":                        {"    sandbox: workspace-write\n    writable_roots: [/fictional/../example-notes]\n", "must be a clean path"},
		"the file system root":                   {"    sandbox: workspace-write\n    writable_roots: [/]\n", "cannot be the file system root"},
		"seventeen roots":                        {"    sandbox: workspace-write\n    writable_roots: [" + seventeenRoots() + "]\n", "at most 16 directories"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := Parse([]byte(strings.Replace(base, "    workdir: /fictional/example-app\n", "    workdir: /fictional/example-app\n"+c.extra, 1)))
			switch {
			case c.want == "" && err != nil:
				t.Fatal(err)
			case c.want == "" && (len(cfg.Loop.Codex.WritableRoots) != 2 || !cfg.Loop.Codex.NetworkAccess):
				t.Fatalf("codex %+v", cfg.Loop.Codex)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
}
