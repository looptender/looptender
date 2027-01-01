package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/userdir"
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

func keptOutside(t *testing.T, path string) bool {
	t.Helper()
	h, _, err := loadSavedHold(path)
	if err != nil {
		t.Fatal(err)
	}
	return h != nil && (h.Stop || h.Paused)
}

func savedHoldFile(path string) (string, error) {
	prefix, err := savedHoldPrefix(path)
	if err != nil {
		return "", err
	}
	return userdir.State("saved-holds", prefix+"example.json")
}

func loadSavedHold(path string) (*savedHold, string, error) {
	file, err := savedHoldFile(path)
	if err != nil {
		return nil, "", err
	}
	mine := func(at string) bool {
		prefix, _ := savedHoldPrefix(path)
		return strings.HasPrefix(filepath.Base(at), prefix)
	}
	holds, unread, err := everySavedHold()
	for _, u := range unread {
		if mine(u.file) {
			return nil, u.file, errors.Join(err, u)
		}
	}
	var all *savedHold
	for _, h := range holds {
		if mine(h.file) {
			if all != nil {
				h.Stop, h.Paused = h.Stop || all.Stop, h.Paused || all.Paused
			}
			all, file = h.savedHold, h.file
		}
	}
	return all, file, err
}
