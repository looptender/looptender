package runner

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/decide"
)

func TestGrokResetForgetsTheSessionAndTheGrokHomeRecordedWithIt(t *testing.T) {
	a := newGrokRunner(t, "ok", true)
	if had, err := NewAntigravity(a.cfg, string(a.dir)).ResetSession(); had || err != nil {
		t.Fatalf("reset before any turn: %v %v", had, err)
	}
	if err := a.Send(context.Background(), "fictional task", "auto"); err != nil {
		t.Fatal(err)
	}
	if obs := settle(t, a); obs.State != decide.Idle {
		t.Fatalf("first turn: %+v", obs)
	}
	first := a.cfg.Env["GROK_HOME"]
	if home, ok := a.dir.grokSessionHome(); !ok || home != grokHome(a.cfg.Env) {
		t.Fatalf("recorded home %q %v", home, ok)
	}
	cfg := a.cfg
	cfg.Env = maps.Clone(a.cfg.Env)
	cfg.Env["GROK_HOME"] = filepath.Join(t.TempDir(), "grok-home-b")
	if err := os.MkdirAll(cfg.Env["GROK_HOME"], 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(cfg.Env["GROK_HOME"], "auth.json"), `{"fictional":true}`)
	moved := func() *Antigravity { return NewAntigravity(cfg, string(a.dir)) }
	if obs, err := moved().Observe(context.Background()); err != nil || !obs.SessionLost {
		t.Fatalf("another GROK_HOME before the reset: %+v %v", obs, err)
	}
	if err := moved().Send(context.Background(), "fictional task", "auto"); !errors.Is(err, errGrokHomeMoved) {
		t.Fatalf("send before the reset: %v", err)
	}
	if had, err := moved().ResetSession(); !had || err != nil {
		t.Fatalf("reset: %v %v", had, err)
	}
	if s, err := a.dir.antigravitySession(); err != nil || s != "" {
		t.Fatalf("saved session after the reset: %q %v", s, err)
	}
	if _, err := os.Lstat(a.dir.path(grokACPSessionHomeName)); !os.IsNotExist(err) {
		t.Fatalf("recorded GROK_HOME after the reset: %v", err)
	}
	for i := 0; i < 3; i++ {
		obs, err := moved().Observe(context.Background())
		if s, _ := a.dir.antigravitySession(); err != nil || obs.SessionLost || obs.State != decide.Idle || s != "" {
			t.Fatalf("a check after the reset: %+v %v %q", obs, err, s)
		}
	}
	if had, err := moved().ResetSession(); had || err != nil {
		t.Fatalf("second reset: %v %v", had, err)
	}
	b := moved()
	if err := b.Send(context.Background(), "fictional new start", "auto"); err != nil {
		t.Fatal(err)
	}
	if obs := settle(t, b); obs.State != decide.Idle || obs.SessionLost {
		t.Fatalf("turn after the reset: %+v", obs)
	}
	if home, ok := a.dir.grokSessionHome(); !ok || home != grokHome(cfg.Env) || home == grokHome(map[string]string{"GROK_HOME": first}) {
		t.Fatalf("the new conversation is not recorded under the new GROK_HOME: %q %v", home, ok)
	}
	if s, err := a.dir.antigravitySession(); err != nil || s == "" {
		t.Fatalf("no session saved after the new start: %q %v", s, err)
	}
	if obs, err := NewAntigravity(a.cfg, string(a.dir)).Observe(context.Background()); err != nil || !obs.SessionLost {
		t.Fatalf("the first GROK_HOME may not resume the new conversation: %+v %v", obs, err)
	}
}

func TestGrokResetFailuresNameGrok(t *testing.T) {
	a := newGrokRunner(t, "ok", true)
	if err := a.Send(context.Background(), "fictional task", "auto"); err != nil {
		t.Fatal(err)
	}
	if obs := settle(t, a); obs.State != decide.Idle {
		t.Fatalf("first turn: %+v", obs)
	}
	failing := errors.New("fixture removal failure")
	restore := removeAntigravitySession
	t.Cleanup(func() { removeAntigravitySession = restore })
	removeAntigravitySession = func(path string) error {
		if filepath.Base(path) == grokACPSessionHomeName {
			return failing
		}
		return restore(path)
	}
	had, err := NewAntigravity(a.cfg, string(a.dir)).ResetSession()
	if !had || err == nil || !strings.HasPrefix(err.Error(), "grok: ") || !strings.Contains(err.Error(), "run session reset again") {
		t.Fatalf("reset with a binding that cannot be removed: %v %v", had, err)
	}
	removeAntigravitySession = restore
	if had, err := NewAntigravity(a.cfg, string(a.dir)).ResetSession(); had || err != nil {
		t.Fatalf("reset run again: %v %v", had, err)
	}
	if _, err := os.Lstat(a.dir.path(grokACPSessionHomeName)); !os.IsNotExist(err) {
		t.Fatalf("recorded GROK_HOME after the second reset: %v", err)
	}
}
