package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/remote"
)

func TestRemoteListServable(t *testing.T) {
	dir := t.TempDir()
	if err := remoteListServable(dir, false); err != nil {
		t.Fatalf("no list: %v", err)
	}
	d, err := remote.LoadDevices(dir)
	if err != nil {
		t.Fatal(err)
	}
	d.Devices = []remote.Device{{ID: "example1", Name: "Example phone", CredentialID: []byte("example"), PairedAt: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)}}
	if err := remote.SaveDevices(dir, d); err != nil {
		t.Fatal(err)
	}
	err = remoteListServable(dir, false)
	if !errors.Is(err, remote.ErrListWithoutPairing) || !strings.Contains(err.Error(), "studio remote forget") || !strings.Contains(err.Error(), "studio remote revoke") {
		t.Fatalf("active list on a build that cannot pair: %v", err)
	}
	if err := remoteListServable(dir, true); err != nil {
		t.Fatalf("build that can pair: %v", err)
	}
	now := time.Now().UTC()
	d.Devices[0].RevokedAt = &now
	if err := remote.SaveDevices(dir, d); err != nil {
		t.Fatal(err)
	}
	if err := remoteListServable(dir, false); err != nil {
		t.Fatalf("list left by forget: %v", err)
	}
}
