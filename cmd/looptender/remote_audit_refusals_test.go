package main

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/remote"
)

func TestRemoteRecordsARefusedReadOfApprovalsOrAwayMode(t *testing.T) {
	for _, path := range []string{"/api/v2/approvals", "/api/v2/approvals/example", "/" + studioAwayPath, "/" + studioAwayPrefix + "example"} {
		h := newRemoteHarness(t)
		h.pairAndSignIn()
		if w := h.do(http.MethodGet, path, nil, nil); w.Code != http.StatusForbidden {
			t.Fatalf("%s: %d", path, w.Code)
		}
		entries, err := h.svc.Audit().Recent(500)
		if err != nil {
			t.Fatal(err)
		}
		var found bool
		for _, e := range entries {
			if e.Action == "get "+path && e.Outcome == "refused" && e.Reason == "not available remotely" && e.Device == "Example phone" && e.Login == "person@example.com" {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s: the refused read is not recorded", path)
		}
	}
}

func TestRemoteStatusSaysWhenARecordCouldNotBeWritten(t *testing.T) {
	svcDir := t.TempDir()
	svc, err := remote.New(remote.Options{Dir: svcDir, Settings: remote.Settings{Version: 1, Enabled: true, Transport: remote.TransportNode, Host: remoteTestHost, AllowedLogins: []string{"person@example.com"}}, CanPair: true})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "lt-ra-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	live := &remoteLive{dir: dir, stop: cancel, presence: noPresence{}, now: time.Now}
	live.setService(svc)
	closeSocket, err := serveRemoteSocket(ctx, dir, live)
	if err != nil {
		t.Fatal(err)
	}
	defer closeSocket()
	status := func(args ...string) string {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := remoteStatusCommand(env{ctx: ctx, stdout: &out, stderr: &errOut}, dir, args); code != exitOK {
			t.Fatalf("status: %d %s", code, errOut.String())
		}
		return out.String()
	}
	if got := status(); !strings.Contains(got, "serving: yes") || strings.Contains(got, "could not be written") {
		t.Fatalf("status before any failure:\n%s", got)
	}
	path := filepath.Join(svcDir, remote.AuditFile)
	_ = os.Remove(path)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	svc.Record(remote.AuditEntry{Action: "example", Outcome: "done"})
	if got := status(); !strings.Contains(got, "remote audit: 1 record(s) could not be written since serving started, the latest at ") {
		t.Fatalf("status after a failed record:\n%s", got)
	}
	if got := status("--json"); !strings.Contains(got, `"audit_records_not_written":1`) || !strings.Contains(got, `"audit_last_not_written_at":"`) {
		t.Fatalf("json status after a failed record:\n%s", got)
	}
}
