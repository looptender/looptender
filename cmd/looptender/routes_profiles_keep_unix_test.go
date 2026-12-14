//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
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

func TestRoutesOwnCopiesTheProfileAndDropsItsName(t *testing.T) {
	for name, keys := range map[string]string{
		"profile only":      "  route_profile: example-profile\n",
		"profile then rule": "  route_profile: example-profile\n  routes_allow:\n    - new_conversation\n",
		"rule then profile": "  routes_allow:\n    - new_conversation\n  route_profile: example-profile\n",
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoutesFixture(t)
			write(t, r.list, routesStandardList+"profiles:\n  example-profile: [large-same]\n", 0o600)
			raw, err := os.ReadFile(r.follower)
			if err != nil {
				t.Fatal(err)
			}
			write(t, r.follower, strings.Replace(string(raw), "  routes: standard\n", "  routes: standard\n"+keys, 1), 0o600)
			code, v, errs := r.change("own", "--loop", "follower-loop", "--yes")
			if code != 0 || v.Outcome != "changed" || strings.Join(v.After, ",") != "large-same" {
				t.Fatalf("own: %d %+v %+v %s", code, v, v.Refusal, errs)
			}
			got, err := os.ReadFile(r.follower)
			if err != nil {
				t.Fatal(err)
			}
			if want := strings.Replace(string(raw), "  routes: standard\n", "  fallbacks: fallbacks.yaml\n", 1); string(got) != want {
				t.Fatalf("configuration:\n%s\nwant:\n%s", got, want)
			}
			if cfg := loadFixture(t, r.follower); cfg.Loop.RouteProfile != "" || strings.Join(candidateIDs(cfg.FallbackSet), ",") != "large-same" {
				t.Fatalf("loaded: %q %v", cfg.Loop.RouteProfile, candidateIDs(cfg.FallbackSet))
			}
		})
	}
}

func TestRoutesCheckNamesALoopWhoseProfileIsMissing(t *testing.T) {
	r := newRoutesFixture(t)
	write(t, r.list, routesStandardList, 0o600)
	raw, err := os.ReadFile(r.follower)
	if err != nil {
		t.Fatal(err)
	}
	write(t, r.follower, strings.Replace(string(raw), "  routes: standard\n", "  routes: standard\n  route_profile: example-missing\n", 1), 0o600)
	var out, errb bytes.Buffer
	if code := run(context.Background(), []string{"routes", "check", "--json", "--directory", r.registry}, &out, &errb); code != 0 {
		t.Fatalf("check: %d %s", code, &errb)
	}
	var v routeCheckOut
	if err := json.Unmarshal(out.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Loops) != 1 || v.Loops[0].Loop != "follower-loop" || v.Loops[0].Problem != "profile_missing" || len(v.Loops[0].Routes) != 0 {
		t.Fatalf("loops: %+v", v.Loops)
	}
	out.Reset()
	if code := run(context.Background(), []string{"routes", "check", "--directory", r.registry}, &out, &errb); code != 0 {
		t.Fatalf("check: %d %s", code, &errb)
	}
	if !strings.Contains(out.String(), "follower-loop: no other routes: route_profile example-missing is not in the list") || strings.Contains(out.String(), "configuration unavailable") {
		t.Fatalf("text: %s", &out)
	}
}
