//go:build unix

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

func TestLanesEnableReportsEarlierRequests(t *testing.T) {
	for _, tc := range []struct {
		name       string
		blocked    bool
		wantCode   int
		wantReport string
	}{
		{"recorded", false, exitOK, "Earlier lane requests removed: 2. Refusals recorded: 2."},
		{"record failed", true, exitFailed, "Earlier lane requests removed: 2. Refusals recorded: 1."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newLanelessCodexFixture(t)
			if err := nativelane.EnsureRequestsDir(x.stateDir); err != nil {
				t.Fatal(err)
			}
			x.writeLaneRequest("docs")
			x.writeLaneRequest("guide")
			if tc.blocked {
				target := filepath.Join(nativelane.RefusedDir(x.stateDir), "guide.json")
				if err := os.MkdirAll(target, 0o700); err != nil {
					t.Fatal(err)
				}
				write(t, filepath.Join(target, "keep"), "occupied", 0o600)
			}
			code, out, errs := x.cli("lanes", "enable", "-c", x.cfg, "--max-active", "2", "--max-per-day", "4", "--yes")
			f, _, err := nativelane.Load(x.stateDir)
			if err != nil || f.Enabled != (tc.wantCode == exitOK) || code != tc.wantCode || checkedPendingCount(t, x.stateDir) != 0 {
				t.Fatalf("enabled %t, load %v, exit %d: %s %s", f.Enabled, err, code, out, errs)
			}
			if rs := nativelane.Refusals(x.stateDir); tc.blocked && (len(rs) != 1 || rs[0].ID != "docs") || !tc.blocked && len(rs) != 2 {
				t.Fatalf("refusals: %+v", rs)
			}
			if !strings.Contains(out, tc.wantReport) || tc.blocked && !strings.Contains(errs, "could not record the refusal") {
				t.Fatalf("cleanup report: %s %s", out, errs)
			}
		})
	}
}

func TestEarlierLaneRequestsStayRemovedWhenTheCheckAfterThemRefuses(t *testing.T) {
	x := newLanelessCodexFixture(t)
	if err := nativelane.EnsureRequestsDir(x.stateDir); err != nil {
		t.Fatal(err)
	}
	x.writeLaneRequest("docs")
	x.writeLaneRequest("guide")
	cfg, err := config.Load(x.cfg)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	guard := func(nativelane.File) error {
		if calls++; calls > 1 {
			return errors.New("the fictional check after the removals refused")
		}
		return nil
	}
	var out, errs bytes.Buffer
	code := lanesTurnOn(env{ctx: t.Context(), stdout: &out, stderr: &errs}, cfg, "codex", 2, 4, nativelane.GitOptions{}, guard)
	f, _, err := nativelane.Load(x.stateDir)
	if err != nil || f.Enabled || code == exitOK || calls != 2 {
		t.Fatalf("enabled %t, load %v, exit %d, %d checks: %s %s", f.Enabled, err, code, calls, out.String(), errs.String())
	}
	if checkedPendingCount(t, x.stateDir) != 0 || len(nativelane.Refusals(x.stateDir)) != 2 {
		t.Errorf("the earlier requests were put back or not recorded as refused: %d pending, %+v", checkedPendingCount(t, x.stateDir), nativelane.Refusals(x.stateDir))
	}
	if !strings.Contains(out.String(), "Earlier lane requests removed: 2. Refusals recorded: 2.") {
		t.Errorf("the removals were not reported: %s", out.String())
	}
}
