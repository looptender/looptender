//go:build !darwin && !linux

package lock

import "testing"

func TestDiagnosticUnsupportedNativeIdentity(t *testing.T) {
	l, err := AcquireNamed(t.TempDir(), Daemon)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if l.DiagnosticLease() != nil {
		t.Fatal("unsupported platform authenticated acquisition")
	}
}
