package testtemp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/codexreach"
)

func Elsewhere(t testing.TB) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "temporary")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, dir)
	}
	shared := codexreach.SharedTemporaryFolder
	codexreach.SharedTemporaryFolder = filepath.Join(root, "shared")
	t.Cleanup(func() { codexreach.SharedTemporaryFolder = shared })
	return dir
}
