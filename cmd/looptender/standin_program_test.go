package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/looptender/looptender/internal/testexec"
)

func standInProgram(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if runtime.GOOS != "windows" {
		testexec.Script(t, path, "#!/bin/sh\nexit 0\n")
		return path
	}
	path += ".bat"
	if err := os.WriteFile(path, []byte("@exit /b 0\r\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}
