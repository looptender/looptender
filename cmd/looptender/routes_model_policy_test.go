//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A change to a loop's own list that switches on a route the loop's model
// policy does not allow is refused, writes nothing and names what the
// policy allows. A route already on outside the policy does not block a
// change that leaves it as it is, and it is never switched off or moved
// because of the policy.
func TestRoutesOwnListModelPolicy(t *testing.T) {
	r := newRoutesFixture(t)
	// claude-other-account runs claude-code claude-fable-5-1, which the
	// policy does not list: it is on and outside before any change.
	insertPolicy(t, r.own.cfg, "  model_policy:\n    label: example-policy-2030-03\n    loop:\n      - {provider: codex, model: example-codex}\n")
	fallbacks := filepath.Join(r.own.dir, "fallbacks.yaml")
	read := func() string {
		b, err := os.ReadFile(fallbacks)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// Control: a route already outside the policy does not block other
	// changes, and switching it off is allowed.
	if code, v, errs := r.change("move", "codex-main", "--to", "1", "--loop", "example-loop", "--yes"); code != 0 || v.Outcome != "changed" {
		t.Fatalf("move with a route already outside: %d %+v %s", code, v, errs)
	}
	if code, v, errs := r.change("off", "claude-other-account", "--loop", "example-loop", "--yes"); code != 0 || v.Outcome != "changed" {
		t.Fatalf("off of the outside route: %d %+v %s", code, v, errs)
	}

	// Switching it back on is refused, in the preview and the apply.
	before := read()
	for _, mode := range []string{"--dry-run", "--yes"} {
		code, v, _ := r.change("on", "claude-other-account", "--loop", "example-loop", mode)
		if code == 0 || v.Outcome != "refused" || v.Refusal == nil || v.Refusal.Code != "model_policy" ||
			!strings.Contains(v.Refusal.Text, "The loop's model policy (example-policy-2030-03, revision ") ||
			!strings.Contains(v.Refusal.Text, "claude-other-account would run claude-code, model claude-fable-5-1, effort medium, which loop.model_policy.loop does not allow; it allows codex model example-codex (any effort).") ||
			!strings.Contains(v.Refusal.Text, "Nothing was changed.") {
			t.Fatalf("on %s: %d %+v", mode, code, v)
		}
	}
	if read() != before {
		t.Fatal("a refused routes on changed the fallbacks file")
	}

	// A ladder edit (the panel's route editor) that switches it on is
	// refused the same way; one that keeps it off is not.
	req := routeChangeRequest{op: "ladder", loop: "example-loop", registry: r.registry, source: "panel", now: time.Now().UTC(),
		order: []string{"primary", "codex-main", "claude-other-account"}}
	if v, code := routeChange(req, true); code == 0 || v.Refusal == nil || v.Refusal.Code != "model_policy" {
		t.Fatalf("ladder switching it on: %d %+v %+v", code, v, v.Refusal)
	}
	if read() != before {
		t.Fatal("a refused ladder edit changed the fallbacks file")
	}
	req.order, req.disabled = []string{"primary", "claude-other-account", "codex-main"}, []string{"claude-other-account"}
	if v, code := routeChange(req, true); code != 0 || v.Outcome != "changed" {
		t.Fatalf("ladder keeping it off: %d %+v", code, v)
	}

}

// Inside the policy, routes on goes through.
func TestRoutesOwnListModelPolicyInside(t *testing.T) {
	r := newRoutesFixture(t)
	insertPolicy(t, r.own.cfg, "  model_policy:\n    loop:\n      - {provider: claude-code, model: claude-fable-5-1, effort: [medium]}\n")
	if code, v, errs := r.change("off", "claude-other-account", "--loop", "example-loop", "--yes"); code != 0 || v.Outcome != "changed" {
		t.Fatalf("off: %d %+v %s", code, v, errs)
	}
	if code, v, errs := r.change("on", "claude-other-account", "--loop", "example-loop", "--yes"); code != 0 || v.Outcome != "changed" {
		t.Fatalf("on inside the policy: %d %+v %s", code, v, errs)
	}
}

// A change to the standard list that switches on, for a loop following
// it, a route that loop's policy does not allow is refused and names the
// loop; a loop following the list that is already on an outside route is
// not blocked or changed by unrelated changes.
func TestRoutesStandardListModelPolicy(t *testing.T) {
	r := newRoutesFixture(t)
	write(t, r.list, routesStandardList, 0o600)
	insertPolicy(t, r.follower, "  model_policy:\n    loop:\n      - {provider: claude-code, model: example-large, effort: [high]}\n      - {provider: codex, model: example-codex}\n")

	before := r.read()
	code, v, _ := r.change("on", "switched-off", "--yes")
	if code == 0 || v.Refusal == nil || v.Refusal.Code != "model_policy" ||
		!strings.Contains(v.Refusal.Text, "Loop follower-loop's model policy (revision ") ||
		!strings.Contains(v.Refusal.Text, "switched-off would run claude-code, model example-other, effort not stated, which loop.model_policy.loop does not allow; it allows claude-code model example-large (effort high); codex model example-codex (any effort).") ||
		!strings.Contains(v.Refusal.Text, "loop.routes_allow") {
		t.Fatalf("on: %d %+v", code, v)
	}
	code, v, _ = r.change("add", "--id", "other-new", "--provider", "claude-code", "--model", "example-other", "--group", "claude-other", "--enter", "same_conversation", "--yes")
	if code == 0 || v.Refusal == nil || v.Refusal.Code != "model_policy" || !strings.Contains(v.Refusal.Text, "other-new would run claude-code, model example-other") {
		t.Fatalf("add outside: %d %+v", code, v)
	}
	req := routeChangeRequest{op: "ladder", registry: r.registry, source: "panel", now: time.Now().UTC(),
		order: []string{"large-same", "codex-new", "codex-headless", "switched-off"}}
	if v, code := routeChange(req, true); code == 0 || v.Refusal == nil || v.Refusal.Code != "model_policy" {
		t.Fatalf("ladder switching it on: %d %+v %+v", code, v, v.Refusal)
	}
	if r.read() != before {
		t.Fatal("a refused standard-list change wrote the list")
	}

	// Inside the policy: added.
	if code, v, errs := r.change("add", "--id", "large-new", "--provider", "claude-code", "--model", "example-large", "--effort", "high", "--group", "claude-large", "--enter", "new_conversation", "--yes"); code != 0 || v.Outcome != "changed" {
		t.Fatalf("add inside: %d %+v %s", code, v, errs)
	}

	// Control: with an outside route already on (written by hand), other
	// changes go through and the route stays where it is.
	write(t, r.list, strings.Replace(routesStandardList, "enter: same_conversation, disabled: true}", "enter: same_conversation}", 1), 0o600)
	if code, v, errs := r.change("move", "switched-off", "--to", "1", "--yes"); code != 0 || v.Outcome != "changed" || !strings.HasPrefix(strings.Join(v.After, ","), "switched-off,") {
		t.Fatalf("move with an outside route on: %d %+v %s", code, v, errs)
	}
	if code, v, errs := r.change("off", "codex-new", "--yes"); code != 0 || v.Outcome != "changed" {
		t.Fatalf("off with an outside route on: %d %+v %s", code, v, errs)
	}
	if !strings.Contains(r.read(), "model: example-other, group: claude-other, enter: same_conversation}") {
		t.Fatalf("the outside route was changed:\n%s", r.read())
	}
}

// A loop with its own list may not start following a standard list that
// would switch on a route its policy does not allow.
func TestRoutesFollowStandardModelPolicy(t *testing.T) {
	r := newRoutesFixture(t)
	write(t, r.list, strings.Replace(routesStandardList, "enter: same_conversation, disabled: true}", "enter: same_conversation}", 1), 0o600)
	insertPolicy(t, r.own.cfg, "  model_policy:\n    loop:\n      - {provider: claude-code, model: example-large}\n      - {provider: claude-code, model: claude-fable-5-1}\n      - {provider: codex, model: example-codex}\n")
	cfgBefore, _ := os.ReadFile(r.own.cfg)
	code, v, _ := r.change("follow-standard", "--loop", "example-loop", "--yes")
	if code == 0 || v.Refusal == nil || v.Refusal.Code != "model_policy" || !strings.Contains(v.Refusal.Text, "switched-off would run claude-code, model example-other") {
		t.Fatalf("follow-standard: %d %+v", code, v)
	}
	if after, _ := os.ReadFile(r.own.cfg); string(after) != string(cfgBefore) {
		t.Fatal("a refused follow-standard changed the configuration")
	}
	write(t, r.list, routesStandardList, 0o600)
	if code, v, errs := r.change("follow-standard", "--loop", "example-loop", "--yes"); code != 0 || v.Outcome != "changed" {
		t.Fatalf("follow-standard inside: %d %+v %s", code, v, errs)
	}
}
