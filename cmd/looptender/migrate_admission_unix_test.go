//go:build unix

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/lock/admission"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/userdir"
)

// Post-move retained-lock cleanup is a Unix contract. Windows remains probe-only.
func TestMigrateAdmissionPostMoveCleanupKeepsTruth(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		rebaseFault, injectMarker bool
	}{
		{"normal-rebase", false, false},
		{"normal-rebase-failure", true, false},
		{"injected-no-finish", false, true},
		{"injected-rebase-failure", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newMigrateHome(t)
			_, _ = admissionTarget(t, h)
			oldProbe, oldRewrite := migrateAdmissionProbe, migrateBeforeRewrite
			defer func() { migrateAdmissionProbe = oldProbe; migrateBeforeRewrite = oldRewrite }()
			var guard *countedAdmission
			migrateAdmissionProbe = func(ctx context.Context, dir string) (migrateAdmissionGuard, error) {
				g, e := admission.TryHoldExisting(ctx, dir)
				if e != nil {
					return nil, e
				}
				guard = &countedAdmission{guard: g, fail: true}
				return guard, nil
			}
			rewrites := 0
			marker := filepath.Join(h.config, userdir.LegacyName+".moving")
			migrateBeforeRewrite = func() {
				rewrites++
				if _, e := os.Stat(marker); !os.IsNotExist(e) {
					t.Fatal("normal Move did not clear its marker", e)
				}
				// Injection only tests skipping Finish; it is not production
				// evidence that a normal completed move retains a marker.
				if tc.injectMarker {
					if e := os.WriteFile(marker, nil, 0600); e != nil {
						t.Fatal(e)
					}
				}
				if tc.rebaseFault {
					p := filepath.Join(h.config, "looptender", "registry", registry.FileName)
					if e := os.WriteFile(p, []byte("invalid"), 0600); e != nil {
						t.Fatal(e)
					}
				}
			}
			code, out, _ := migrateAdmissionRun(t, "--apply")
			if code != exitFailed || out.Outcome != "failed" || !strings.Contains(out.Message, errMigrateCleanup.Error()) {
				t.Fatal(code, out)
			}
			if guard == nil || guard.calls.Load() != 1 || rewrites != 1 {
				t.Fatal("cleanup/rebase not once", rewrites)
			}
			moved := false
			for _, p := range out.Places {
				if p.Done {
					moved = true
				}
			}
			if !moved || strings.Contains(out.Message, "Nothing was moved") {
				t.Fatal("move hidden", out)
			}
			if _, e := os.Stat(marker); tc.injectMarker && e != nil || !tc.injectMarker && !os.IsNotExist(e) {
				t.Fatal("remaining continuation state changed", tc.injectMarker, e)
			}
			if !strings.Contains(out.Message, "Final cleanup (Finish) was skipped") || strings.Contains(out.Message, "markers were retained") {
				t.Fatal("cleanup outcome overstated", out.Message)
			}
			if target, e := os.Readlink(filepath.Join(h.config, userdir.LegacyName)); e != nil || target != userdir.Name {
				t.Fatal("normal moved alias lost", target, e)
			}
			if tc.rebaseFault {
				if !strings.Contains(out.Message, "rebasing also failed") {
					t.Fatal("rebase error hidden", out)
				}
			} else if out.References == 0 {
				t.Fatal("moved references not rebased", out)
			}
		})
	}
}
