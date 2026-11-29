package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMemoryInventoryUpgradeScopeRefusals(t *testing.T) {
	for _, kind := range []string{"resident", "service", "scheduled", "client", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			r, req, report, d := upgradeFixture(t)
			raw, _ := os.ReadFile(r.Scope)
			var s upgradeScope
			_ = json.Unmarshal(raw, &s)
			s.Profiles = append(s.Profiles, upgradeProfile{ID: "known-extra", Kind: kind})
			_ = os.WriteFile(r.Scope, mustUpgradeJSON(t, s), 0600)
			calls := 0
			d.startup = func() (upgradeIdentity, string, error) { calls++; return upgradeIdentity{}, "", errMemoryUpgrade }
			out, ok := upgradeRun(t, r, req, report, d, true, memoryMax)
			if ok || out.Upgrade.Reason != "unsupported_profile_kind" || len(out.Upgrade.ProfileRefs) != 2 || calls != 0 {
				t.Fatalf("extra profile erased or lifecycle work attempted: %+v calls=%d", out.Upgrade, calls)
			}
		})
	}
	for _, bad := range []string{
		`{"version":1,"profiles":[],"stableLaunch":true}`,
		`{"version":1,"profiles":[],"compatible":true}`,
		`{"version":1,"version":1,"profiles":[]}`,
		`{"Version":1,"profiles":[]}`,
	} {
		r, req, report, d := upgradeFixture(t)
		_ = os.WriteFile(r.Scope, []byte(bad), 0600)
		if _, ok := upgradeRun(t, r, req, report, d, true, memoryMax); ok {
			t.Fatal("scope verdict/duplicate/case accepted")
		}
	}
	t.Run("different selected bytes", func(t *testing.T) {
		r, req, report, d := upgradeFixture(t)
		_ = os.Chmod(filepath.Join(filepath.Dir(r.Target), "looptender"), 0700)
		_ = os.WriteFile(filepath.Join(filepath.Dir(r.Target), "looptender"), []byte("same banner, different bytes"), 0500)
		out, ok := upgradeRun(t, r, req, report, d, true, memoryMax)
		if ok || out.Upgrade.Reason != "direct_scope_unavailable" {
			t.Fatal("selected bytes became loaded-image proof")
		}
	})
	t.Run("not executable", func(t *testing.T) {
		r, req, report, d := upgradeFixture(t)
		if err := os.Chmod(filepath.Join(filepath.Dir(r.Target), "looptender"), 0400); err != nil {
			t.Fatal(err)
		}
		if _, ok := upgradeRun(t, r, req, report, d, true, memoryMax); ok {
			t.Fatal("non-executable selected artifact accepted")
		}
	})
	t.Run("startup missing", func(t *testing.T) {
		r, req, report, d := upgradeFixture(t)
		d.startup = func() (upgradeIdentity, string, error) { return upgradeIdentity{}, "", errMemoryUpgrade }
		if _, ok := upgradeRun(t, r, req, report, d, true, memoryMax); ok {
			t.Fatal("unknown startup file accepted")
		}
	})
}
func TestMemoryInventoryUpgradeScopeDedupAndBounds(t *testing.T) {
	r, _, _, d := upgradeFixture(t)
	raw, _ := os.ReadFile(r.Scope)
	var s upgradeScope
	_ = json.Unmarshal(raw, &s)
	for i := 1; i < 16; i++ {
		p := s.Profiles[0]
		p.ID = strings.Repeat("x", i)
		s.Profiles = append(s.Profiles, p)
	}
	_ = os.WriteFile(r.Scope, mustUpgradeJSON(t, s), 0600)
	artifactPath, err := inspectUpgradePath(s.Profiles[0].Executable, false)
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	open := d.files.open
	d.files.open = func(p string, c bool) (*os.File, error) {
		if p == artifactPath.Path {
			reads++
		}
		return open(p, c)
	}
	observation, err := observeUpgradeScope(context.Background(), r.Scope, r.Target, "", d.files, d.startup)
	if err != nil || reads != 1 || len(observation.Artifacts) != 16 {
		t.Fatalf("artifact work not deduplicated: %d %v", reads, err)
	}
	s.Profiles = append(s.Profiles, s.Profiles[0])
	_ = os.WriteFile(r.Scope, mustUpgradeJSON(t, s), 0600)
	if _, err := observeUpgradeScope(context.Background(), r.Scope, r.Target, "", d.files, d.startup); err == nil {
		t.Fatal("17 profiles truncated")
	}
	_ = os.WriteFile(r.Scope, []byte(strings.Repeat(" ", upgradeScopeMax+1)), 0600)
	if _, err := observeUpgradeScope(context.Background(), r.Scope, r.Target, "", d.files, d.startup); err == nil {
		t.Fatal("scope size bound ignored")
	}
}
