package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/remote"
)

func TestRemoteServeWritesThePendingRefusalCountWhenItStops(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	isolateTestUserDir(t, t.TempDir())
	dir := shortSocketDir(t)
	if err := remote.SaveSettings(dir, remote.Settings{Enabled: true, Transport: remote.TransportServe, ServePort: 47999, Host: remoteTestHost, AllowedLogins: []string{"person@example.com"}}); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	saved := remoteStartServe
	t.Cleanup(func() { remoteStartServe = saved })
	remoteStartServe = func(context.Context, int, func(context.Context, ...string) ([]byte, error)) (*serveTransport, error) {
		return &serveTransport{ln: ln, host: remoteTestHost, stopped: make(chan struct{})}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out, errOut bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- remoteServeCommand(env{ctx: ctx, stdout: &out, stderr: &errOut}, dir, []string{"--directory", dir + "/registry"})
	}()
	client := &http.Client{Timeout: 10 * time.Second}
	defer client.CloseIdleConnections()
	for i := 0; i < 5; i++ {
		r, err := http.NewRequest(http.MethodGet, "http://"+ln.Addr().String()+"/", strings.NewReader(""))
		if err != nil {
			t.Fatal(err)
		}
		r.Host = remoteTestHost
		r.Header.Set(remoteLoginHeader, "someone@example.com")
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("status %d", resp.StatusCode)
		}
	}
	cancel()
	select {
	case code := <-done:
		if code != exitOK {
			t.Fatalf("serve: %d %s", code, errOut.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("serve did not stop")
	}
	entries, err := remote.NewAudit(dir).Recent(100)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Repeated != 0 || entries[1].Repeated != 4 || entries[1].Login != "someone@example.com" {
		t.Fatalf("audit after serving stopped: %+v", entries)
	}
}
