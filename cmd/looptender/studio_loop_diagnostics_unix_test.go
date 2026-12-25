//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

func TestStudioLoopDiagnosticsRejectsSpecialRecords(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	w := fx.w
	w.h.changes = nil
	original := string(mustRead(t, fx.bbOwnCfg))
	write(t, fx.bbOwnCfg, strings.Replace(original, "fallbacks: fallbacks.yaml", "routes: standard", 1), 0600)
	cfg, err := config.Load(fx.bbOwnCfg)
	if err != nil {
		t.Fatal(err)
	}
	dir := cfg.Loop.StateDir
	diagnostics := studioWorkPrefix + fx.bbOwnKey + "/diagnostics?identifiers=1"
	classic := dockPRDeliveryPath + "?loop=" + fx.headlessStdKey + "&identifiers=1"
	var st state.File
	st.NoteContext(state.Primary, state.ContextReading{At: fx.now, UsedTokens: 10, WindowTokens: 100})
	if err := state.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	read := func(t *testing.T) studioLoopUsage {
		t.Helper()
		res := w.request("GET", diagnostics, "", nil)
		var report studioLoopDiagnostics
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &report) != nil || report.Loop != fx.bbOwnKey {
			t.Fatalf("diagnostics returned %d", res.Code)
		}
		if r := w.dockPage("GET", classic, "", nil); r.Code != 200 {
			t.Fatalf("classic read returned %d after diagnostics", r.Code)
		}
		return report.Usage
	}
	if got := read(t); got.Context == "Unavailable" || len(got.Days) != 1 {
		t.Fatal("fixture has no context")
	}
	path := filepath.Join(dir, state.FileName)
	raw := string(mustRead(t, path))
	write(t, path, raw+strings.Repeat(" ", 1<<20), 0600)
	if got := read(t); got.Context != "Unavailable" || len(got.Days) != 0 {
		t.Error("used oversized state")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	write(t, path+".old", raw, 0600)
	if err := os.Symlink(path+".old", path); err != nil {
		t.Fatal(err)
	}
	if got := read(t); got.Context != "Unavailable" || len(got.Days) != 0 {
		t.Error("followed state link")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{state.FileName, incident.FileName, state.ActivityRollupFileName, supervise.CurrentRouteName} {
		t.Run(name, func(t *testing.T) {
			if name == state.ActivityRollupFileName {
				j := incident.Journal{SchemaVersion: incident.SchemaVersion, Dropped: 1, NextSequence: 2, Records: []incident.Record{}}
				b, err := json.Marshal(j)
				if err != nil {
					t.Fatal(err)
				}
				journal := filepath.Join(dir, incident.FileName)
				write(t, journal, string(b), 0600)
				defer os.Remove(journal)
				if _, err := incident.LoadRecorded(dir); err != nil {
					t.Fatal(err)
				}
			}
			if name == supervise.CurrentRouteName {
				st.ActiveTarget = "removed"
				st.Context.Target = st.ActiveTarget
				if err := state.Save(dir, st); err != nil {
					t.Fatal(err)
				}
				defer os.Remove(path)
				current := filepath.Join(dir, name)
				write(t, current, "version: 1\nroute: {id: removed, provider: claude-code, model: example-large, group: example-large, enter: same_conversation}\n", 0600)
				if got := read(t); got.Context == "Unavailable" || len(got.Days) != 1 {
					t.Fatal("missing context for the saved route")
				}
				if err := os.Remove(current); err != nil {
					t.Fatal(err)
				}
			}
			p := filepath.Join(dir, name)
			if err := syscall.Mkfifo(p, 0600); err != nil {
				t.Fatal(err)
			}
			defer os.Remove(p)
			timer := time.AfterFunc(3*time.Second, func() {
				if f, err := os.OpenFile(p, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
					f.Close()
				}
			})
			t.Cleanup(func() { timer.Stop() })
			got := read(t)
			if !timer.Stop() || got.Context != "Unavailable" || len(got.Days) != 0 || got.History == "" {
				t.Fatalf("blocked or used a pipe: %+v", got)
			}
		})
	}
}
