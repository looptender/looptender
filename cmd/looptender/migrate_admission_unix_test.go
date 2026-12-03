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
	for _, rebaseFault := range []bool{false, true} {
		t.Run(map[bool]string{false: "rebase", true: "rebase-failure"}[rebaseFault], func(t *testing.T) {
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
				if e := os.WriteFile(marker, nil, 0600); e != nil {
					t.Fatal(e)
				}
				if rebaseFault {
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
			if _, e := os.Stat(marker); e != nil {
				t.Fatal("Finish cleared uncertain continuation", e)
			}
			if rebaseFault {
				if !strings.Contains(out.Message, "rebasing also failed") {
					t.Fatal("rebase error hidden", out)
				}
			} else if out.References == 0 {
				t.Fatal("moved references not rebased", out)
			}
		})
	}
}
