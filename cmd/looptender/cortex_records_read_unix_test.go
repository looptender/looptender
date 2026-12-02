//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCortexRecordsNoFollowBoundedReads(t *testing.T) {
	p := recordsInput(t, "fictional bytes")
	b, e := readCortexRecordFile(p, int64(len("fictional bytes")))
	if e != nil || string(b) != "fictional bytes" {
		t.Fatal("control failed", e)
	}
	dir := filepath.Dir(p)
	finalLink := filepath.Join(dir, "link.md")
	if e = os.Symlink(p, finalLink); e != nil {
		t.Fatal(e)
	}
	parentLink := filepath.Join(dir, "parent")
	if e = os.Symlink(dir, parentLink); e != nil {
		t.Fatal(e)
	}
	fifo := filepath.Join(dir, "fifo.md")
	if e = unix.Mkfifo(fifo, 0600); e != nil {
		t.Fatal(e)
	}
	for _, file := range []string{finalLink, filepath.Join(parentLink, filepath.Base(p)), fifo, dir, p + "absent", filepath.Join(dir, ".") + "/../" + filepath.Base(dir) + "/" + filepath.Base(p)} {
		if data, err := readCortexRecordFile(file, 100); err == nil || data != nil {
			t.Fatal("unsafe file admitted", file)
		}
	}
	for _, max := range []int64{0, -1, 3, 3 << 20} {
		if data, err := readCortexRecordFile(p, max); err == nil || data != nil {
			t.Fatal("byte bound")
		}
	}
	if e = os.WriteFile(p, []byte(strings.Repeat("a", (2<<20)+1)), 0600); e != nil {
		t.Fatal(e)
	}
	if data, err := readCortexRecordFile(p, 2<<20); err == nil || data != nil {
		t.Fatal("large file read")
	}
}
