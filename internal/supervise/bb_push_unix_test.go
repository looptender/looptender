//go:build unix

package supervise

import (
	"context"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBBPushSupervisorReservedEpisodesAcrossReentry(t *testing.T) {
	for _, kind := range []string{"await_user", "child_error"} {
		for _, mode := range []string{"accepted", "unknown", "muted", "dry"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				w := newWorld(t, true, false)
				obs := decide.Observation{State: decide.Active}
				if kind == "await_user" {
					obs.AwaitingInput = true
				} else {
					obs.ErroredChildren = children("thr_example_child")
				}
				w.primary(obs)
				dir := t.TempDir()
				cli := filepath.Join(dir, "bb")
				t.Setenv("BB_CLI", cli)
				t.Setenv("EXAMPLE_PUSH_DIR", dir)
				level := "all"
				if mode == "muted" {
					level = "muted"
				}
				os.WriteFile(filepath.Join(dir, "level"), []byte(`{"threadId":"thr_primary","own":"inherit","effective":"`+level+`","source":"global"}`), 0600)
				reply := `{"ok":true,"channels":["web"]}`
				if mode == "unknown" {
					reply = `{"ok":true`
				}
				os.WriteFile(filepath.Join(dir, "reply"), []byte(reply), 0600)
				testexec.Script(t, cli, `#!/bin/sh
case "$1 $2" in
 'thread show') printf '%s\n' '{"thread":{"id":"thr_primary","projectId":"proj_example","environmentId":"env_example","archivedAt":null,"deletedAt":null},"environment":{"id":"env_example","projectId":"proj_example","hostId":"host_example"}}';;
 'push-notifications thread') cat "$EXAMPLE_PUSH_DIR/level";;
 'push-notifications send') printf 'send\n' >> "$EXAMPLE_PUSH_DIR/sends";cat "$EXAMPLE_PUSH_DIR/reply";;
 *) exit 90;;
esac
`)
				cfg := config.Report{Format: "bb-push", Scheme: "bb-push", Events: []string{kind}, Timeout: config.Duration{Duration: 3 * time.Second}, BBPush: &config.BBPushReport{CLI: cli, Thread: "thr_primary", Project: "proj_example", Environment: "env_example", Host: "host_example"}}
				w.cfg.Loop.Report = &cfg
				for i := 0; i < 3; i++ {
					r, err := report.NewRecorded(cfg, w.dir)
					if err != nil {
						t.Fatal(err)
					}
					opts := w.opts(t0.Add(time.Duration(i) * time.Minute))
					opts.Reporter = r
					opts.DryRun = mode == "dry"
					if _, err := Tick(context.Background(), w.cfg, opts); err != nil {
						t.Fatal(err)
					}
				}
				b, _ := os.ReadFile(filepath.Join(dir, "sends"))
				want := 1
				if mode == "muted" || mode == "dry" {
					want = 0
				}
				if strings.Count(string(b), "send\n") != want {
					t.Fatalf("wrong attempts: %q", b)
				}
				if mode != "dry" {
					st, err := state.Load(w.dir)
					if err != nil {
						t.Fatal(err)
					}
					if kind == "await_user" && !st.AwaitingReported {
						t.Fatal("missing persisted input episode")
					}
					if kind == "child_error" && (st.ChildErrorReport == nil || st.ChildErrorReport.Reports != 1) {
						t.Fatal("missing child episode")
					}
				}
			})
		}
	}
}
