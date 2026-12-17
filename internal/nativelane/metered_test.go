package nativelane

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestALaneNeverStartsOnAMeteredRoute(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := Enable(dir, 2, 3, "claude-code"); err != nil {
		t.Fatal(err)
	}
	f := &fakeSpawn{}
	r := spawnRequest(t, dir, "docs")
	r.Agent.Billing = "metered"
	if _, err := Spawn(context.Background(), r, f.deps(now)); !errors.Is(err, ErrMetered) || len(f.gitCalls) != 0 {
		t.Fatalf("spawn: %v", err)
	}
	enableCodex(t, dir, 2, 3)
	q := codexRequest(t, dir, "docs")
	q.Agent.Billing = "metered"
	if _, err := RequestSpawn(q, now); !errors.Is(err, ErrMetered) || checkedPendingCount(t, dir) != 0 {
		t.Fatalf("request: %v", err)
	}
}
