//go:build darwin || linux

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestInitPathReachesTheFileFromAShell(t *testing.T) {
	home := filepath.Join(t.TempDir(), "example home")
	file := filepath.Join(home, "Example Folder", "it's", "looptender.yaml")
	plain := filepath.Join(home, "Example Folder", "looptender.yaml")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{file, plain} {
		write(t, p, "x", 0o600)
		for _, shell := range []string{"sh", "bash", "zsh"} {
			bin, err := exec.LookPath(shell)
			if err != nil {
				continue
			}
			cmd := exec.Command(bin, "-c", "printf %s "+initShell{home: home}.path(p))
			cmd.Env = append(os.Environ(), "HOME="+home)
			if got, err := cmd.Output(); err != nil || string(got) != p {
				t.Errorf("%s: got %q %v, want %q", shell, got, err, p)
			}
		}
	}
}
