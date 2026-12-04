//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/prready"
)

func TestPRDeliveryCanonicalAncestorAliasMovement(t *testing.T) {
	cfg := deliveryFixture(t)
	deliveryTrack(t, cfg)
	oldParent := filepath.Dir(cfg.Loop.StateDir)
	moved := oldParent + "-moved"
	t.Cleanup(func() { os.RemoveAll(moved) })
	ops := realDeliveryOps()
	ops.before = func(stage string) {
		if stage == "queried" {
			if e := os.Rename(oldParent, moved); e != nil {
				t.Fatal(e)
			}
			if e := os.Symlink(moved, oldParent); e != nil {
				t.Fatal(e)
			}
		}
	}
	calls := 0
	if _, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, ops); e == nil {
		t.Fatal("canonical alias movement published")
	}
	r := deliveryLoad(t, cfg)
	if r.Settled != nil || r.Pending == nil || calls != 6 {
		t.Fatal(r)
	}
}
func TestPRDeliveryRejectsSymlinkLeaves(t *testing.T) {
	for _, leaf := range []string{"tick.lock", "control.lock", "control.json", prready.DeliveryFile} {
		t.Run(leaf, func(t *testing.T) {
			cfg := deliveryFixture(t)
			deliveryTrack(t, cfg)
			p := filepath.Join(cfg.Loop.StateDir, leaf)
			if e := os.Rename(p, p+"-real"); e != nil {
				t.Fatal(e)
			}
			if e := os.Symlink(p+"-real", p); e != nil {
				t.Fatal(e)
			}
			calls := 0
			if _, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps()); e == nil {
				t.Fatal("symlink admitted")
			}
			if calls != 0 {
				t.Fatal("queried unsafe leaf")
			}
		})
	}
}
