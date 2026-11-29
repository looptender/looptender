//go:build unix

package lock

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestDiagnosticExecAndFIFO(t *testing.T) {
	l, dir := diagnosticLock(t)
	lease := l.DiagnosticLease()
	fd, restore, err := l.KeepAcrossExec()
	if err != nil {
		t.Fatal(err)
	}
	restore()
	if _, ok := lease.Sample(); ok {
		t.Fatal("failed exec restore revived capability")
	}
	// The inherited handle remains exclusion-compatible, but cannot publish proof.
	dup, err := unix.Dup(int(fd))
	if err != nil {
		t.Fatal(err)
	}
	inherited, err := Inherit(uintptr(dup), filepath.Join(dir, Daemon+".lock"))
	if err != nil {
		unix.Close(dup)
		t.Fatal(err)
	}
	if inherited.DiagnosticLease() != nil {
		t.Fatal("inherited capability")
	}
	defer inherited.Release()
	p := filepath.Join(dir, "example-record")
	os.WriteFile(p, []byte("example"), 0600)
	started := time.Now()
	_, err = openEvidenceWith(p, false, func(path string) (*os.File, error) {
		os.Remove(path)
		if err := unix.Mkfifo(path, 0600); err != nil {
			t.Fatal(err)
		}
		return openEvidence(path)
	})
	if err == nil || time.Since(started) > time.Second {
		t.Fatal("FIFO replacement was accepted or blocked", err)
	}
}

func TestDiagnosticConcurrentExecAndRelease(t *testing.T) {
	l, _ := diagnosticLock(t)
	lease := l.DiagnosticLease()
	start, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		<-start
		_, restore, err := l.KeepAcrossExec()
		if err == nil {
			restore()
		}
	}()
	close(start)
	if err := l.Release(); err != nil {
		t.Fatal(err)
	}
	<-done
	if _, ok := lease.Sample(); ok {
		t.Fatal("concurrent exec/release revived lease")
	}
	if _, _, err := l.KeepAcrossExec(); err == nil {
		t.Fatal("released descriptor exposed")
	}
}
