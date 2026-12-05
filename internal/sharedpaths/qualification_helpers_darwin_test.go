package sharedpaths

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
)

// Qualification-only entry points: runner selects these explicitly. Ordinary
// suites retain their existing profile and do not accidentally run Git-154 work.
func TestQualificationHelpers(t *testing.T) {
	if os.Getenv("FC3_QUALIFICATION_FIXTURES") != "git154" {
		t.Skip("explicit isolated qualification only")
	}
	for _, kind := range []string{"clean", "process", "external", "textconv", "fsmonitor", "hooks"} {
		t.Run(kind, func(t *testing.T) {
			root, base := fixtureRepo(t)
			owned := t.TempDir()
			marker := filepath.Join(owned, "invoked")
			helper := filepath.Join(owned, "helper")
			if e := os.WriteFile(helper, []byte("#!/bin/sh\nprintf invoked > "+strconv.Quote(marker)+"\nexit 1\n"), 0700); e != nil {
				t.Fatal(e)
			}
			keys := map[string]string{"clean": "filter.fixture.clean", "process": "filter.fixture.process", "external": "diff.external", "textconv": "diff.fixture.textconv", "fsmonitor": "core.fsmonitor", "hooks": "core.hooksPath"}
			value := helper
			if kind == "hooks" {
				value = owned
				if e := os.Rename(helper, filepath.Join(owned, "post-index-change")); e != nil {
					t.Fatal(e)
				}
			}
			// Only repository-local fictional data. Configuration refusal is required,
			// irrespective of whether a particular command would invoke this driver.
			fixtureGit(t, root, "config", keys[kind], value)
			before := fixtureInventory(t, root)
			out, e := fixtureCollect(t, root, base, root)
			if e == nil || out != nil {
				t.Fatal("helper configuration admitted")
			}
			if _, e = os.Lstat(marker); !os.IsNotExist(e) {
				t.Fatal("helper executed or marker unknown")
			}
			if !reflect.DeepEqual(before, fixtureInventory(t, root)) {
				t.Fatal("helper refusal modified repository")
			}
		})
	}
}

func TestQualificationProductionFence(t *testing.T) {
	if os.Getenv("FC3_QUALIFICATION_FIXTURES") != "git154" {
		t.Skip("explicit isolated qualification only")
	}
	root, base := fixtureRepo(t)
	if v := fixtureGit(t, root, "--version"); v != "git version 2.39.5 (Apple Git-154)" {
		t.Fatalf("candidate identity %.128q", v)
	}
	before := fixtureInventory(t, root)
	out, e := fixtureCollect(t, root, base, root)
	if e == nil || out != nil {
		t.Fatal("production fence admitted candidate")
	}
	if !reflect.DeepEqual(before, fixtureInventory(t, root)) {
		t.Fatal("production refusal modified repository")
	}
}
