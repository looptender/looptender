package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func standInProgram(t *testing.T, dir, name string) string {
	t.Helper()
	text := "#!/bin/sh\nexit 0\n"
	if runtime.GOOS == "windows" {
		name, text = name+".bat", "@exit /b 0\r\n"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}
