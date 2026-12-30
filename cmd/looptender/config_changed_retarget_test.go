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
