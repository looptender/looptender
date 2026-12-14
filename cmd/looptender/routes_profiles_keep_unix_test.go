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

	"github.com/looptender/looptender/internal/config"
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

func (r *routesFixture) followProfile(profile string) {
	r.t.Helper()
	raw, err := os.ReadFile(r.follower)
	if err != nil {
		r.t.Fatal(err)
	}
	write(r.t, r.follower, strings.Replace(string(raw), "  routes: standard\n", "  routes: standard\n  route_profile: "+profile+"\n", 1), 0o600)
}

func (r *routesFixture) text(args ...string) string {
	r.t.Helper()
	var out, errb bytes.Buffer
	if code := run(context.Background(), args, &out, &errb); code != 0 {
		r.t.Fatalf("%v: %d %s %s", args, code, &out, &errb)
	}
	return out.String() + errb.String()
}

func TestRoutesOwnPreviewSaysWhatTheCopyLeavesOut(t *testing.T) {
	r := newRoutesFixture(t)
	write(t, r.list, routesStandardList+"profiles:\n  example-profile: [large-same, switched-off, gone-route]\n", 0o600)
	r.followProfile("example-profile")
	got := r.text("routes", "own", "--loop", "follower-loop", "--directory", r.registry, "--dry-run")
	for _, want := range []string{
		"loop.route_profile: example-profile is removed",
		"left out of the copy: switched-off (switched off in the standard list)",
		"left out of the copy: gone-route (named by the profile but not in the standard list)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("preview lacks %q:\n%s", want, got)
		}
	}
}

func TestRouteProfileMissingIsNamedEverywhere(t *testing.T) {
	r := newRoutesFixture(t)
	write(t, r.list, routesStandardList, 0o600)
	r.followProfile("example-missing")
	const want = "route_profile example-missing is not in the standard route list (profile_missing)"
	for name, args := range map[string][]string{
		"status":      {"status", "-c", r.follower},
		"validate":    {"validate", "-c", r.follower},
		"routes list": {"routes", "list", "--directory", r.registry},
		"removal":     {"routes", "remove", "codex-headless", "--directory", r.registry, "--dry-run"},
	} {
		got := r.text(args...)
		if !strings.Contains(got, want) || strings.Contains(got, config.StandardRoutesUnreadable) || strings.Contains(got, "no route is left") {
			t.Errorf("%s does not name the cause:\n%s", name, got)
		}
	}
	_, v, _, _ := r.list_("--json")
	if f := loopView(t, v, "follower-loop"); f.ListProblem != "profile_missing" || f.RouteProfile != "example-missing" {
		t.Errorf("routes list: %+v", f)
	}
	if code, out, errs := r.change("remove", "codex-headless", "--dry-run"); code != 0 || len(out.Loops) != 1 || out.Loops[0].ProfileMissing != "example-missing" {
		t.Errorf("removal preview: %d %+v %s", code, out, errs)
	}
	cfg := loadFixture(t, r.follower)
	facts := atLimitFactsOf(cfg, nil, &clientControls{Enabled: true}, time.Now())
	if at := studioAtLimitOf(facts, nil, true); at == nil || !strings.Contains(at.Detail, "route profile example-missing") {
		t.Errorf("at a limit: %+v", at)
	}
}

func TestRouteProfileProblemTextNamesTheKey(t *testing.T) {
	if got := routesProblemText(config.RoutesProfileMissing); !strings.Contains(got, "loop.route_profile") || !strings.Contains(got, "does not fall back") {
		t.Fatalf("text = %q", got)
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
