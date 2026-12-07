package testexec

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type TB interface {
	Helper()
	Fatalf(format string, args ...any)
}

const shebang = "#!/bin/sh\n"

const warmVariable = "KEEPGOING_TESTEXEC_WARM"

func guarded(t TB, content string) []byte {
	t.Helper()
	if !strings.HasPrefix(content, shebang) {
		t.Fatalf("testexec: script must start with %q", shebang)
	}
	return []byte(shebang + `[ -z "${` + warmVariable + `:-}" ] || exit 0` + "\n" + content[len(shebang):])
}

func Script(t TB, path, content string) {
	t.Helper()
	body := guarded(t, content)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatalf("testexec: %v", err)
	}
	if err := os.WriteFile(path, body, 0o755); err != nil {
		t.Fatalf("testexec: %v", err)
	}
	warm(t, path)
}

func Shared(t TB, path, content string) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		Script(t, path, content)
		return
	}
	body := guarded(t, content)
	dir, master := sharedPath(body)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatalf("testexec: %v", err)
	}
	if existing, err := os.ReadFile(master); err == nil && bytes.Equal(existing, body) && os.Link(master, path) == nil {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("testexec: %v", err)
	}
	staging, err := os.CreateTemp(dir, ".staging-*")
	if err != nil {
		t.Fatalf("testexec: %v", err)
	}
	name := staging.Name()
	defer os.Remove(name)
	_, err = staging.Write(body)
	if err == nil {
		err = staging.Chmod(0o755)
	}
	if closeErr := staging.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatalf("testexec: %v", err)
	}
	warm(t, name)
	if err := os.Rename(name, master); err != nil {
		t.Fatalf("testexec: %v", err)
	}
	if err := os.Link(master, path); err != nil {
		t.Fatalf("testexec: %v", err)
	}
}

func sharedPath(body []byte) (dir, master string) {
	sum := sha256.Sum256(body)
	dir = filepath.Join(os.TempDir(), "keepgoing-testexec")
	return dir, filepath.Join(dir, hex.EncodeToString(sum[:]))
}

func warm(t TB, path string) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		return
	}
	if err := runOnce(path, append(os.Environ(), warmVariable+"=1"), true); err != nil {
		t.Fatalf("testexec: first run of %s: %v", filepath.Base(path), err)
	}
}

func ReportNames(out string, names ...string) string {
	var b strings.Builder
	for _, n := range names {
		b.WriteString(`if [ "${` + n + `+set}" = set ]; then echo ` + n + ` >> '` + out + `'; fi` + "\n")
	}
	return b.String()
}
