package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSmolvmTurnSkipsPermissionsOnlyWhenChosen(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("turn.sh runs in a Linux machine")
	}
	published, err := os.ReadFile("../../examples/smolvm/turn.sh")
	if err != nil {
		t.Fatal(err)
	}
	const off = "\nskip_permissions=no\n"
	if strings.Count(string(published), off) != 1 {
		t.Fatal("the published turn.sh must set skip_permissions=no exactly once")
	}
	for _, tc := range []struct {
		name, choice, session, want string
	}{
		{"published", "no", "", "sandbox= args=-p --output-format json"},
		{"published, later turn", "no", "example-session", "sandbox= args=-p --output-format json --resume example-session"},
		{"unrecognised value", "true", "", "sandbox= args=-p --output-format json"},
		{"chosen", "yes", "", "sandbox=1 args=-p --output-format json --dangerously-skip-permissions"},
		{"chosen, later turn", "yes", "example-session", "sandbox=1 args=-p --output-format json --dangerously-skip-permissions --resume example-session"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work, bin := t.TempDir(), t.TempDir()
			for _, dir := range []string{"turn", "project"} {
				if err := os.Mkdir(filepath.Join(work, dir), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			script := strings.Replace(string(published), off, "\nskip_permissions="+tc.choice+"\n", 1)
			script = strings.ReplaceAll(script, "/work/", work+"/")
			for path, text := range map[string]string{
				filepath.Join(work, "turn.sh"):        script,
				filepath.Join(work, "turn", "prompt"): "Example prompt.",
				filepath.Join(work, "session"):        tc.session,
				filepath.Join(bin, "claude"):          "#!/bin/sh\necho \"sandbox=$IS_SANDBOX args=$*\"\n",
				filepath.Join(bin, "node"):            "#!/bin/sh\nexit 0\n",
			} {
				if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("sh", filepath.Join(work, "turn.sh"))
			cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("turn.sh: %v: %s", err, out)
			}
			got, err := os.ReadFile(filepath.Join(work, "turn", "result.json"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(string(got)) != tc.want {
				t.Errorf("got %q, want %q", strings.TrimSpace(string(got)), tc.want)
			}
		})
	}
}
