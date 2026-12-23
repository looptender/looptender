package nativelane

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAwaitRequestIsBounded(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	if _, err := RequestAwait(dir, "example-loop", "", now); !errors.Is(err, ErrNoRequestFolder) {
		t.Fatal(err)
	}
	if err := EnsureRequestsDir(dir); err != nil {
		t.Fatal(err)
	}
	for _, note := range []string{strings.Repeat("x", MaxAwaitNote+1), "\xff"} {
		if _, err := RequestAwait(dir, "example-loop", note, now); !errors.Is(err, ErrAwaitNote) {
			t.Fatal(err)
		}
	}
	longest := strings.Repeat("\x01", MaxAwaitNote)
	if _, err := RequestAwait(dir, "example-loop", longest, now); err != nil {
		t.Fatal(err)
	}
	if r, bad := PendingAwait(dir, "example-loop"); bad != "" || r == nil || r.Note != longest {
		t.Fatal("the longest note was not read back", bad)
	}
	if _, err := RequestAwait(dir, "example-loop", "second", now); !errors.Is(err, ErrAwaitPending) {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(RequestsDir(dir), AwaitRequestName), []byte(strings.Repeat(" ", maxAwaitRequestBytes+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, bad := PendingAwait(dir, "example-loop"); r != nil || bad == "" {
		t.Fatal("an oversized request was read")
	}
}

func TestAwaitRequestIsNeverALaneRequest(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	enableCodex(t, dir, 1, 1)
	if _, err := RequestAwait(dir, "example-loop", "a fictional question", now); err != nil {
		t.Fatal(err)
	}
	if good, bad, err := PendingRequests(dir, "example-loop"); err != nil || len(good)+len(bad) != 0 || checkedPendingCount(t, dir) != 0 {
		t.Fatal(good, bad, err)
	}
	if _, err := RequestSpawn(codexRequest(t, dir, "docs"), now); err != nil {
		t.Fatal("the request used a lane's place", err)
	}
	if _, err := RefusePending(dir, "example-loop", now, "the loop was stopped"); err != nil {
		t.Fatal(err)
	}
	if _, err := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(&fakeSpawn{}, now, true)); err != nil {
		t.Fatal(err)
	}
	if r, bad := PendingAwait(dir, "example-loop"); r == nil || bad != "" {
		t.Fatal("lane handling removed the request", bad)
	}
}
