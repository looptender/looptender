package main

import (
	"bytes"
	"context"
	"runtime"
	"strings"
	"testing"
)

func TestAGoalFolderIsRefusedWithAFixedLineWhereItIsNotBuilt(t *testing.T) {
	switch runtime.GOOS {
	case "darwin", "linux":
		if !goalFilesOnThisSystem {
			t.Fatal("a goal folder is built for macOS and Linux")
		}
	case "windows":
		if goalFilesOnThisSystem {
			t.Fatal("a goal folder is not built for Windows")
		}
	}
	old, oldPerson := goalFilesSupported, goalFolderByPerson
	t.Cleanup(func() { goalFilesSupported, goalFolderByPerson = old, oldPerson })
	goalFilesSupported = false
	goalFolderByPerson = func() bool { return true }
	for name, run := range map[string]func(env) int{
		"scan": func(e env) int { return goalsCommand(e, []string{"scan"}) },
		"add": func(e env) int {
			return goalsFolderCommand(e, []string{"add", t.TempDir()}, strings.NewReader("yes\n"))
		},
	} {
		var out, errOut bytes.Buffer
		if code := run(env{context.Background(), &out, &errOut}); code != exitFailed || strings.TrimSpace(errOut.String()) != goalFilesUnsupportedLine || out.Len() != 0 {
			t.Errorf("%s: %d\n%s\n%s", name, code, out.String(), errOut.String())
		}
	}
	if facts := (goalFilesSource{}).facts(goalOfferEntry{Source: "files", Identity: "fictionalfile1"}, goalOfferT0); facts.SourceOn {
		t.Errorf("the source counts as on: %+v", facts)
	}
	for _, args := range [][]string{nil, {"folder"}, {"folder", "move"}, {"scan", "now"}, {"watch"}} {
		var out, errOut bytes.Buffer
		if code := goalsCommand(env{context.Background(), &out, &errOut}, args); code != exitUsage || !strings.Contains(errOut.String(), "looptender goals scan") {
			t.Errorf("%v: %d %s", args, code, errOut.String())
		}
	}
}
