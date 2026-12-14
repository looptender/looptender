package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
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

func shortSocketDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("studio remote serve opens a Unix control socket")
	}
	dir, err := os.MkdirTemp("", "ltr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if len(filepath.Join(dir, remoteSocketName)) > 100 {
		t.Skipf("the temporary folder %s is too long for a Unix socket path", dir)
	}
	return dir
}

func serveWithStubs(t *testing.T, canPair bool, transport string) (int, string, int) {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	isolateTestUserDir(t, t.TempDir())
	dir := shortSocketDir(t)
	if err := remote.SaveSettings(dir, remote.Settings{Enabled: true, Transport: transport, ServePort: 47999}); err != nil {
		t.Fatal(err)
	}
	d, err := remote.LoadDevices(dir)
	if err != nil {
		t.Fatal(err)
	}
	d.Devices = []remote.Device{{ID: "example1", Name: "Example phone", CredentialID: []byte("example")}}
	if err := remote.SaveDevices(dir, d); err != nil {
		t.Fatal(err)
	}
	started := 0
	savedNode, savedServe, savedCan := remoteStartNode, remoteStartServe, remoteServeCanPair
	t.Cleanup(func() { remoteStartNode, remoteStartServe, remoteServeCanPair = savedNode, savedServe, savedCan })
	remoteStartNode = func(context.Context, string, string, func(nodeStatus)) (*nodeTransport, error) {
		started++
		return nil, errors.New("example transport not started")
	}
	remoteStartServe = func(context.Context, int, func(context.Context, ...string) ([]byte, error)) (*serveTransport, error) {
		started++
		return nil, errors.New("example transport not started")
	}
	remoteServeCanPair = func() bool { return canPair }
	var out, errOut bytes.Buffer
	code := remoteServeCommand(env{ctx: context.Background(), stdout: &out, stderr: &errOut}, dir, []string{"--directory", dir + "/registry"})
	return code, errOut.String(), started
}

func TestRemoteServeRefusesBeforeTheTransportStarts(t *testing.T) {
	for _, transport := range []string{remote.TransportNode, remote.TransportServe} {
		code, stderr, started := serveWithStubs(t, false, transport)
		if code != exitFailed || started != 0 || !strings.Contains(stderr, remote.ErrListWithoutPairing.Error()) || !strings.Contains(stderr, "build with the presence helper that paired them") {
			t.Fatalf("%s: exit %d, transport starts %d, stderr %q", transport, code, started, stderr)
		}
	}
}

func TestRemoteServeReachesTheTransportWhenItCanPair(t *testing.T) {
	for _, transport := range []string{remote.TransportNode, remote.TransportServe} {
		code, stderr, started := serveWithStubs(t, true, transport)
		if code != exitFailed || started != 1 || strings.Contains(stderr, remote.ErrListWithoutPairing.Error()) {
			t.Fatalf("%s: exit %d, transport starts %d, stderr %q", transport, code, started, stderr)
		}
	}
}
