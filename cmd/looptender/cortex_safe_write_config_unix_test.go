//go:build darwin || linux

package main

import (
	"github.com/looptender/looptender/internal/cortexjournal"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCortexSafeWriteThroughALoopConfig(t *testing.T) {
	f := newFixture(t)
	private, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, private)
	mem := cortexSafeMemory(t)
	if code, _, e := f.run("memory-dir", "set", "--path", mem); code != exitOK {
		t.Fatal(e)
	}
	t.Setenv("BB_THREAD_ID", "thr_example")
	code, _, e := cortexSafeRun(t, "note", "append", "-c", f.cfg, "--file", "coordinator/WORK.md", "--text", "Through the loop.")
	if code != 0 {
		t.Fatal(e)
	}
	j := cortexSafeJournal(t, mem)
	if j[0].By != (cortexjournal.By{Kind: cortexjournal.ByPerson, Loop: "example-loop"}) {
		t.Fatalf("%+v", j[0].By)
	}
	link := filepath.Join(filepath.Dir(mem), "linked-memory")
	os.Symlink(mem, link)
	if code, _, _ := f.run("memory-dir", "set", "--path", link); code == exitOK {
		t.Fatal("a loop named a linked memory path; -c must resolve it as --memory does")
	}
	code, _, e = cortexSafeRun(t, "note", "append", "-c", f.cfg, "--loop", "example-other", "--file", "coordinator/WORK.md", "--text", "x")
	if code == 0 || !strings.Contains(e, "loop_mismatch") {
		t.Fatal("--loop overrode the configured loop", e)
	}
	if code, out, _ := cortexSafeRun(t, "check", "-c", f.cfg); code != 0 {
		t.Fatal(out)
	}
	if _, err := os.Stat(filepath.Join(mem, ".journal", "writes.jsonl")); err != nil {
		t.Fatal(err)
	}
}
