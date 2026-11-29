package lock

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func diagnosticLock(t *testing.T) (*Lock, string) {
	t.Helper()
	dir := t.TempDir()
	l, err := AcquireNamed(dir, Daemon)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Release() })
	if l.DiagnosticLease() == nil {
		t.Skip("native local diagnostic identity unsupported")
	}
	return l, dir
}
func TestDiagnosticAcquisitionEligibility(t *testing.T) {
	l, dir := diagnosticLock(t)
	s, ok := l.DiagnosticLease().Sample()
	if !ok || s.Acquisition == "" || s.SampledAt.IsZero() {
		t.Fatal(s, ok)
	}
	if other, err := AcquireNamed(dir, Daemon); err != ErrHeld {
		if other != nil {
			other.Release()
		}
		t.Fatal(err)
	}
	for _, name := range []string{Tick, "example"} {
		x, err := AcquireNamed(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		if x.DiagnosticLease() != nil {
			t.Fatal("non-daemon capability")
		}
		x.Release()
	}
	if err := l.Release(); err != nil {
		t.Fatal(err)
	}
	if _, ok := l.DiagnosticLease().Sample(); ok {
		t.Fatal("released lease sampled")
	}
	x, err := AcquireNamedShared(dir, Daemon)
	if err != nil {
		t.Fatal(err)
	}
	if x.DiagnosticLease() != nil {
		t.Fatal("shared capability")
	}
	x.Release()
	x, err = HoldFile(filepath.Join(dir, Daemon+".lock"))
	if err != nil {
		t.Fatal(err)
	}
	if x.DiagnosticLease() != nil {
		t.Fatal("HoldFile capability")
	}
	x.Release()
	x, err = AcquireNamed(dir, Daemon)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Release()
	next, _ := x.DiagnosticLease().Sample()
	if next.Acquisition == s.Acquisition {
		t.Fatal("acquisition token reused")
	}
}
func TestDiagnosticReleaseSampleRace(t *testing.T) {
	l, _ := diagnosticLock(t)
	lease := l.DiagnosticLease()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < 128; n++ {
				lease.Sample()
			}
		}()
	}
	l.RevokeDiagnostic()
	wg.Wait()
	for n := 0; n < 8; n++ {
		if _, ok := lease.Sample(); ok {
			t.Fatal("revoked lease revived")
		}
	}
	// Revocation is diagnostic only; exclusion remains until normal Release.
	if x, err := AcquireNamed(filepath.Dir(l.f.Name()), Daemon); err != ErrHeld {
		if x != nil {
			x.Release()
		}
		t.Fatal("revocation changed exclusion", err)
	}
	var releases sync.WaitGroup
	for i := 0; i < 4; i++ {
		releases.Add(1)
		go func() { defer releases.Done(); l.Release() }()
	}
	releases.Wait()
}
func TestEvidenceReplacementAndShape(t *testing.T) {
	_, dir := diagnosticLock(t)
	p := filepath.Join(dir, "example-record")
	os.WriteFile(p, []byte("example"), 0600)
	e, err := OpenEvidence(p, false)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	old := p + ".old"
	if err := os.Rename(p, old); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(p, []byte("example"), 0600)
	if e.Unchanged() {
		t.Fatal("replaced record accepted")
	}
	// Deterministic replacement between lstat and open, exercising real no-follow open.
	_, err = openEvidenceWith(p, false, func(path string) (*os.File, error) {
		os.Remove(path)
		if err := os.Symlink(old, path); err != nil {
			t.Fatal(err)
		}
		return openEvidence(path)
	})
	if err == nil {
		t.Fatal("followed replacement symlink")
	}
}
