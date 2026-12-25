package scenario

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHarnessSharesOneGitProxy(t *testing.T) {
	t.Parallel()
	proxyOf := func() string {
		w := NewWorld(t, scenarioStart)
		w.installGitProxy()
		for _, kv := range w.env {
			if path, ok := strings.CutPrefix(kv, "PATH="); ok {
				proxy := filepath.Join(filepath.SplitList(path)[0], "git"+exe)
				cmd := exec.Command(proxy, "--version")
				cmd.Env = w.env
				if out, err := cmd.CombinedOutput(); err != nil || !strings.HasPrefix(string(out), "git version") {
					t.Fatalf("%s: %v\n%s", proxy, err, out)
				}
				return proxy
			}
		}
		t.Fatal("the scenario has no PATH")
		return ""
	}
	if first, second := proxyOf(), proxyOf(); first != second {
		t.Fatalf("each scenario runs a new file: %s, %s", first, second)
	}
}
