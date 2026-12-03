//go:build windows

package admission

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAdmissionWindowsMetadataReadWhileHeld(t *testing.T) {
	dir := t.TempDir()
	g := held(t, dir)
	p := filepath.Join(dir, Name)
	for i := 0; i < 2; i++ {
		st, e := leafInfo(p)
		if e != nil || !st.Mode().IsRegular() || st.Size() != 1 {
			t.Fatalf("attribute snapshot while held: %v %v", st, e)
		}
	}
	state(t, dir, Pending)
	g.Release()
	state(t, dir, Free)
}
func TestAdmissionWindowsMetadataFailuresAreChecked(t *testing.T) {
	dir := t.TempDir()
	g := held(t, dir)
	g.Release()
	p := filepath.Join(dir, Name)
	if _, e := metadataInfo(p, func(string) (*os.File, error) { return nil, os.ErrPermission }, (*os.File).Close); e == nil {
		t.Fatal("metadata open failure hidden")
	}
	closes := 0
	closeFault := func(f *os.File) error { closes++; f.Close(); return os.ErrPermission }
	if st, e := metadataInfo(p, openMetadata, closeFault); st != nil || e == nil || closes != 1 {
		t.Fatal("metadata close uncertainty accepted", st, e, closes)
	}
	io := defaults()
	io.lstat = func(p string) (os.FileInfo, error) { return metadataInfo(p, openMetadata, closeFault) }
	if s, e := query(context.Background(), dir, io); s != Unknown || !errors.Is(e, ErrUnknown) {
		t.Fatal("failed metadata made query free", s, e)
	}
	if g, e := acquire(context.Background(), dir, true, io); g != nil || !errors.Is(e, ErrUnknown) {
		t.Fatal("failed metadata admitted", e)
	}
}
