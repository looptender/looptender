package main

import (
	"path/filepath"
	"testing"
)

func ownWritableHome(t *testing.T) {
	t.Helper()
	home := filepath.Join(t.TempDir(), "own-home")
	for _, name := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(name, home)
	}
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
}
