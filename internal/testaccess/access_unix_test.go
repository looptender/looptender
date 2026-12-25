//go:build unix

package testaccess

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrivateRefusesAnyOtherMode(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for path, modes := range map[string][]os.FileMode{file: {0o644, 0o640, 0o606, 0o400, 0o700}, dir: {0o755, 0o710, 0o600, 0o500}} {
		for _, mode := range modes {
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
			if privateProblem(path) == "" {
				t.Errorf("mode %04o passed for %s", mode, filepath.Base(path))
			}
		}
		if err := os.Chmod(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}
