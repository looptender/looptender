//go:build unix

package main

import (
	"strings"
	"testing"
	"time"
)

func TestStandardListEditsKeepProfiles(t *testing.T) {
	r := newRoutesFixture(t)
	profiles := "profiles:\n  example-profile: [codex-headless, large-same]\n"
	write(t, r.list, routesStandardList+profiles, 0o600)

	req := routeChangeRequest{op: "ladder", registry: r.registry, source: "panel", now: time.Now().UTC(),
		order: []string{"codex-new", "large-same", "codex-headless", "switched-off"}, disabled: []string{"switched-off"}}
	if v, code := routeChange(req, true); code != 0 || v.Outcome != "changed" {
		t.Fatalf("reorder: %d %+v %+v", code, v, v.Refusal)
	}
	if got := r.read(); !strings.HasSuffix(got, profiles) {
		t.Fatalf("reordering dropped or moved the profiles:\n%s", got)
	}
	if code, v, errs := r.change("remove", "codex-headless", "--yes"); code != 0 || v.Outcome != "changed" {
		t.Fatalf("remove: %d %+v %s", code, v, errs)
	}
	if got := r.read(); !strings.Contains(got, profiles) {
		t.Fatalf("removing a route dropped the profiles:\n%s", got)
	}
}
