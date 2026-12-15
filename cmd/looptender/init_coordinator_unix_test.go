//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestCoordinatorProfilePersonCheckByPlatform(t *testing.T) {
	for _, c := range []struct {
		name        string
		goos        string
		agentParent bool
		marker      bool
		want        bool
	}{
		{"darwin, a person", "darwin", false, false, true},
		{"linux, a person", "linux", false, false, true},
		{"darwin, an agent parent", "darwin", true, false, false},
		{"linux, an agent parent", "linux", true, false, false},
		{"linux, a marker", "linux", false, true, false},
		{"windows reads only the markers", "windows", true, false, true},
		{"windows, a marker", "windows", false, true, false},
		{"another system, a marker", "freebsd", false, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			asPerson(t)
			withReviewLevelChain(t, c.agentParent)
			if c.marker {
				t.Setenv("LOOPTENDER_SUPERVISED_LOOP", "example-loop")
			}
			if got := coordinatorProfilePersonCheckFor(c.goos); got != c.want {
				t.Fatalf("got %t, want %t", got, c.want)
			}
		})
	}
}

func TestCreateCoordinatorBriefsChecksWhatItMade(t *testing.T) {
	setup := t.TempDir()
	old := syscall.Umask(0o277)
	p, err := createCoordinatorBriefs(setup)
	syscall.Umask(old)
	if err == nil || !strings.Contains(err.Error(), "not 0700") {
		t.Fatalf("a briefs folder made 0500 by the umask was accepted: %q %v", p, err)
	}
}

func TestInitRollbackKeepsABriefsFolderItDidNotMake(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "example-loop")
	files := map[string][]byte{"example.txt": []byte("example\n")}
	planted := filepath.Join(dir, coordinatorBriefsDir)
	_, err := writeInitDefaultWith(dir, files, nil, func(d string) (string, error) {
		if err := os.Mkdir(planted, 0o700); err != nil {
			t.Fatal(err)
		}
		return createCoordinatorBriefs(d)
	})
	if err == nil {
		t.Fatal("a briefs folder that was already there was used")
	}
	if info, err := os.Lstat(planted); err != nil || !info.IsDir() {
		t.Fatalf("rollback removed a folder this run did not make: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "example.txt")); !os.IsNotExist(err) {
		t.Fatal("a setup file was written")
	}
}
