//go:build unix

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEndToEndStatusAllowsForLanesMovedAtALimit(t *testing.T) {
	setup := func(lanes string) *fixture {
		f := newFixture(t)
		bin := filepath.Join(f.dir, "bin")
		write(t, filepath.Join(f.dir, "fallbacks.yaml"), fmt.Sprintf(`version: 1
redundancy: {min_healthy: 1, span: candidate}
probe: {every: 4h, ttl: 6h, timeout: 10s}
candidates:
  - id: small
    adapter: bb
    provider: claude-code
    group: small-model-limit
    bb: {thread: thr_primary, cli: %[1]s/bb, switch_in_place: true, model: example-small, reasoning: low%[2]s}
    probe: {model: example-small, cli: %[1]s/claude}
`, bin, lanes), 0o600)
		b, err := os.ReadFile(f.cfg)
		if err != nil {
			t.Fatal(err)
		}
		cfg := strings.Replace(string(b), "bb: {thread: thr_primary, cli:", "bb: {thread: thr_primary, model: example-large, reasoning: high, cli:", 1)
		if cfg == string(b) {
			t.Fatal("fixture config changed")
		}
		write(t, f.cfg, cfg, 0o600)
		f.run("enable")
		write(t, filepath.Join(f.bbDir, "thr_primary.children"), `[{"id":"thr_child_a"}]`, 0o600)
		for _, status := range []string{"active", "error"} {
			write(t, filepath.Join(f.bbDir, "thr_child_a.show"), fmt.Sprintf(`{"thread":{"id":"thr_child_a","parentThreadId":"thr_primary","status":%q,"queuedMessageCount":0}}`, status), 0o600)
			f.tick()
		}
		return f
	}
	said := func(f *fixture, command string) string {
		code, out, errs := f.run(command)
		if code != exitOK {
			t.Fatalf("%s: %d %s %s", command, code, out, errs)
		}
		return out
	}
	f := setup(", lanes: same")
	out := said(f, "status")
	for _, want := range []string{
		"lanes at a limit: a lane that stops at a usage limit moves down this loop's list to example-small",
		"as last recorded, not read from BB now",
		"1 direct child thread(s) in error at that check (historical); keepgoing does not otherwise retry or message them, and stops them only for stop --lanes; a lane at a usage limit may be moved and told to continue",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "does not retry or message them") {
		t.Errorf("status contradicts itself:\n%s", out)
	}
	if out := said(f, "context"); !strings.Contains(out, `may change the model of a lane that stopped at a usage limit and tell it "Please continue."`) || strings.Contains(out, "does not message or create them") {
		t.Errorf("context:\n%s", out)
	}
	if out := said(f, "timeline"); !strings.Contains(out, "keepgoing messages one only when it moves it at a usage limit under lanes: same") {
		t.Errorf("timeline:\n%s", out)
	}
	f = setup("")
	if out := said(f, "status"); strings.Contains(out, "lanes at a limit:") || !strings.Contains(out, "keepgoing does not retry or message them, and stops them only for stop --lanes\n") {
		t.Errorf("status without the setting:\n%s", out)
	}
	if out := said(f, "context"); !strings.Contains(out, "does not message or create them") {
		t.Errorf("context without the setting:\n%s", out)
	}
}
