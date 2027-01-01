package admission

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
)

func TestAdmissionPeerCreatingFirstIsBusy(t *testing.T) {
	requireSupported(t)
	dir := t.TempDir()
	var peer *Guard
	var once sync.Once
	io := defaults()
	io.point = func(at string) {
		if at != "before-open" {
			return
		}
		once.Do(func() {
			g, e := Acquire(context.Background(), dir)
			if e != nil {
				t.Fatal(e)
			}
			peer = g
		})
	}
	g, e := acquire(context.Background(), dir, true, io)
	defer peer.Release()
	if g != nil || !errors.Is(e, ErrBusy) {
		t.Fatalf("peer created first: guard %v error %v", g != nil, e)
	}
}

func TestAdmissionStopsOpeningAFileThatKeepsAppearing(t *testing.T) {
	requireSupported(t)
	dir := t.TempDir()
	opens := 0
	io := defaults()
	io.lstat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	io.open = func(string, bool, bool) (*os.File, error) {
		opens++
		return nil, os.ErrExist
	}
	g, e := acquire(context.Background(), dir, true, io)
	if g != nil || e != ErrUnknown || opens != openAttempts {
		t.Fatalf("guard %v error %v after %d opens, want %d", g != nil, e, opens, openAttempts)
	}
}
