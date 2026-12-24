//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
)

func TestDamagedPermissionRecordsSendNoSecondAnswer(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	bb, tg, cfg := f.permissionSetup(t, onePrompt())
	f.afk(t, "--level", "routine", "--for", "2h")
	allow, _, _ := f.askedPrompt(t, cfg, tg, "")
	bb.mu.Lock()
	bb.failNext = true
	bb.mu.Unlock()
	if toast, _ := f.tap(allow); toast != "Outcome unknown." || len(bb.answered()) != 1 {
		t.Fatalf("setup: %q %v", toast, bb.answered())
	}
	path := filepath.Join(f.awayDir, away.PermissionsName)
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	damaged := strings.NewReplacer(`"event":"claimed"`, `"event":"claimed`, `"event":"unknown"`, `"event":"unknown`).Replace(string(good))
	if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
		t.Fatal(err)
	}
	toast, text := f.tap(allow)
	if toast != "Not answered." || !strings.Contains(text, away.PermissionsName) || len(bb.answered()) != 1 {
		t.Fatalf("a tap on damaged records = %q %q, bb calls %v", toast, text, bb.answered())
	}
	sent := len(tg.prompts())
	if errs := f.checkAt(cfg, 10*time.Minute); !strings.Contains(errs, away.PermissionsName) || len(tg.prompts()) != sent {
		t.Fatalf("a check on damaged records: %q, %d notices, had %d", errs, len(tg.prompts()), sent)
	}
	if out := f.statusText(t); !strings.Contains(out, away.PermissionsName) {
		t.Fatalf("status does not name the records: %s", out)
	}
	if now, err := os.ReadFile(path); err != nil || string(now) != damaged {
		t.Fatalf("the damaged records changed: %v", err)
	}
}

func TestDamagedPermissionGapsAreShownAndKept(t *testing.T) {
	for name, damaged := range map[string]string{"empty": "", "truncated": `{"id":"aw-`, "garbage": "not a record"} {
		t.Run(name, func(t *testing.T) {
			f := newAwayFixture(t, awayT0)
			bb, tg, cfg := f.permissionSetup(t, onePrompt())
			f.afk(t, "--level", "routine", "--for", "2h")
			path := filepath.Join(f.awayDir, away.PermissionGapName)
			if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
				t.Fatal(err)
			}
			bb.broken = map[string]bool{"int_one": true}
			errs := f.checkAt(cfg, time.Minute)
			if now, err := os.ReadFile(path); err != nil || string(now) != damaged || !strings.Contains(errs, away.PermissionGapName) {
				t.Fatalf("record %q %v, warnings %q", now, err, errs)
			}
			if out := f.statusText(t); !strings.Contains(out, away.PermissionGapName) {
				t.Fatalf("status does not name the record: %s", out)
			}
			bb.broken = nil
			f.checkAt(cfg, 2*time.Minute)
			if len(tg.prompts()) != 1 {
				t.Fatalf("a readable prompt was held back: %d notices", len(tg.prompts()))
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			f.checkAt(cfg, 3*time.Minute)
			if out := f.statusText(t); strings.Contains(out, away.PermissionGapName) {
				t.Fatalf("still shown after the file was removed: %s", out)
			}
		})
	}
}
