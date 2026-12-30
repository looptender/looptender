//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/state"
)

func TestRetargetDoesNotAskBBThroughAChangedConfigurationsProgram(t *testing.T) {
	eachConfigNote(t, func(t *testing.T, note string) {
		f := newThreadFixture(t)
		write(t, filepath.Join(f.bbDir, "spawn.lost"), "", 0o600)
		write(t, filepath.Join(f.bbDir, "spawn.unlisted"), "", 0o600)
		if v := f.tick(); v["action"] != "await_user" {
			t.Fatalf("%v", v)
		}
		dir := filepath.Join(f.dir, "state")
		program, ran := recordingProgram(t)
		fallbacks := filepath.Join(f.dir, "fallbacks.yaml")
		raw, err := os.ReadFile(fallbacks)
		if err != nil {
			t.Fatal(err)
		}
		write(t, fallbacks, strings.ReplaceAll(string(raw), filepath.Join(f.dir, "bin", "bb"), program), 0o600)
		recordedBeforeAnEdit(t, f.cfg, dir, note)
		code, _, errs := f.run("retarget", "codex-main")
		st, _ := state.Load(dir)
		if ran() != "" {
			t.Errorf("the changed file's program ran: %s", ran())
		}
		if code != exitFailed || !strings.Contains(errs, "retarget refused: "+note) || !strings.Contains(errs, "--discard-pending-thread") || st.NewThreadIntent == nil || st.Target() != state.Primary {
			t.Errorf("%d %s %+v", code, errs, st.NewThreadIntent)
		}
		code, out, errs := f.run("retarget", "codex-main", "--discard-pending-thread")
		st, _ = state.Load(dir)
		if ran() != "" {
			t.Errorf("the changed file's program ran: %s", ran())
		}
		if code != exitOK || !strings.Contains(out, "BB was not asked") || !strings.Contains(out, "is discarded and stays counted") || st.NewThreadIntent != nil || st.Target() != "codex-main" {
			t.Errorf("discard: %d %s %s", code, out, errs)
		}
		if code, _, errs := f.run("retarget", "primary"); code != exitOK {
			t.Errorf("with nothing pending: %d %s", code, errs)
		}
	})
}

func TestRetargetDoesNotApplyAModelThroughAChangedConfigurationsProgram(t *testing.T) {
	const withModel = ", model: claude-fable-5-1, reasoning: medium}"
	for _, tc := range []struct {
		name, options, target string
		own, refused          bool
	}{
		{"model and effort", withModel, "claude-other-account", true, true},
		{"model", ", model: claude-fable-5-1}", "claude-other-account", true, true},
		{"effort", ", reasoning: medium}", "claude-other-account", true, true},
		{"neither", "}", "claude-other-account", true, false},
		{"another route", withModel, "codex-main", true, false},
		{"no program of its own", withModel, "claude-other-account", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eachConfigNote(t, func(t *testing.T, note string) {
				f := newFixture(t)
				dir := filepath.Join(f.dir, "state")
				program, ran := recordingProgram(t)
				fallbacks := filepath.Join(f.dir, "fallbacks.yaml")
				raw, err := os.ReadFile(fallbacks)
				if err != nil {
					t.Fatal(err)
				}
				bb := filepath.Join(f.dir, "bin", "bb")
				text := strings.Replace(string(raw), "cli: "+bb+withModel, "cli: "+bb+tc.options, 1)
				if tc.own {
					text = strings.ReplaceAll(text, "cli: "+bb, "cli: "+program)
				} else {
					text = strings.ReplaceAll(text, "cli: "+bb, "cli: bb")
				}
				write(t, fallbacks, text, 0o600)
				recordedBeforeAnEdit(t, f.cfg, dir, note)
				code, _, errs := f.run("retarget", tc.target)
				st, err := state.Load(dir)
				if err != nil {
					t.Fatal(err)
				}
				if ran() != "" {
					t.Errorf("the changed file's program ran: %s", ran())
				}
				if tc.refused && (code != exitFailed || !strings.Contains(errs, "retarget refused: "+note) || st.Target() != state.Primary) {
					t.Errorf("%d %s, target %s", code, errs, st.Target())
				}
				if !tc.refused && (code != exitOK || st.Target() != tc.target) {
					t.Errorf("%d %s, target %s", code, errs, st.Target())
				}
			})
		})
	}
}
