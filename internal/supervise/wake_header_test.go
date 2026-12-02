package supervise

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

type bbNamedAdapter struct{ *fakeAdapter }

func (bbNamedAdapter) Name() string { return "bb" }

// Every message to a BB thread starts with the fixed line; a headless or
// other target gets the configured prompt unchanged.
func TestWakeHeaderOnlyForBBTargets(t *testing.T) {
	for _, bb := range []bool{true, false} {
		w := newWorld(t, true, false)
		p := w.primary(decide.Observation{State: decide.Idle})
		o := w.opts(t0)
		if bb {
			o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return bbNamedAdapter{p}, nil }
		}
		if res, err := Tick(context.Background(), w.cfg, o); err != nil || res.Action != "wake" || len(p.sent) != 1 {
			t.Fatalf("bb=%v: %+v %v", bb, res, err)
		}
		want, _ := prompt.Wake(w.cfg.Loop)
		if bb {
			want = prompt.WakeHeader(w.cfg.Loop.Name) + "\n\n" + want
		}
		if p.sent[0] != want {
			t.Fatalf("bb=%v: sent %q, want %q", bb, p.sent[0], want)
		}
		if !bb && strings.Contains(p.sent[0], "Automatic looptender wake") {
			t.Fatal("header sent to a target that is not a BB thread")
		}
	}
}

// The real BB adapter exposes the same destination for title observation and
// sends. The stand-in makes extra observations visible without running BB.
type titledBBAdapter struct{ *fakeAdapter }

func (titledBBAdapter) Name() string             { return "bb" }
func (a titledBBAdapter) ObservedThread() string { return a.convKey }

func TestWakeHeaderFollowsCurrentDisplayNameWithoutRenamingLoop(t *testing.T) {
	const slug = "example-coordinator-antigravity-2"
	const currentThread = "thr_examplecodex"
	const currentTitle = "Example coordinator (Codex)"
	for _, tc := range []struct {
		name, source, observedTitle, want string
		corruptName                       bool
	}{
		{name: "transferred automatic title", source: state.DisplayNameThreadTitle, observedTitle: currentTitle, want: currentTitle},
		{name: "legacy automatic title", source: state.DisplayNameTitleTrimmed, observedTitle: currentTitle, want: currentTitle},
		{name: "custom name stays pinned", source: state.DisplayNameSet, observedTitle: currentTitle, want: "Custom project work"},
		{name: "legacy inherited stays pinned", source: state.DisplayNameInherited, observedTitle: currentTitle, want: "Custom project work"},
		{name: "automatic inheritance follows target", source: state.DisplayNameInheritedTitle, observedTitle: currentTitle, want: currentTitle},
		{name: "stale other target is ignored", source: state.DisplayNameThreadTitle, want: slug},
		{name: "no display records", want: slug},
		{name: "unusable title", observedTitle: "\x00\u202e\n", want: slug},
		{name: "clean and mask current title", observedTitle: "Example\nwork\x07\u202e /home/example/private", want: "Example work [hidden]"},
		{name: "unreadable provenance", corruptName: true, observedTitle: currentTitle, want: slug},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, true, false)
			w.cfg.Loop.Name = slug
			w.cfg.Loop.Agent.BB.Thread = currentThread
			if tc.source != "" {
				if err := state.NoteThreadTitle(w.dir, "thr_exampleold", "Example coordinator (Antigravity)", nil, t0); err != nil {
					t.Fatal(err)
				}
				name := "Old automatic name"
				if tc.source == state.DisplayNameSet || tc.source == state.DisplayNameInherited {
					name = "Custom project work"
				}
				if err := state.SaveDisplayName(w.dir, name, tc.source, t0); err != nil {
					t.Fatal(err)
				}
			}
			if tc.corruptName {
				if err := os.WriteFile(filepath.Join(w.dir, state.DisplayNameName), []byte("invalid"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			// A normal observation may update the title cache, but must not
			// rewrite an existing person's name or automatic provenance.
			beforeName, _ := os.ReadFile(filepath.Join(w.dir, state.DisplayNameName))
			beforeControl, err := os.ReadFile(filepath.Join(w.dir, control.FileName))
			if err != nil {
				t.Fatal(err)
			}
			p := w.primary(decide.Observation{State: decide.Idle, Title: tc.observedTitle})
			p.convKey, p.convKnown = currentThread, true
			opts := w.opts(t0)
			opts.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return titledBBAdapter{p}, nil }
			res, err := Tick(context.Background(), w.cfg, opts)
			if err != nil || res.Action != "wake" || len(p.sent) != 1 {
				t.Fatalf("tick: %+v %v; sends=%v", res, err, p.sent)
			}
			want := "Automatic looptender wake for loop " + tc.want + ": not a new instruction from a person and not an approval.\n\nkeep going"
			if p.sent[0] != want {
				t.Fatalf("wake %q, want %q", p.sent[0], want)
			}
			if p.observed != 1 {
				t.Fatalf("extra observations: %d", p.observed)
			}
			if w.cfg.Loop.Name != slug || w.cfg.Loop.StateDir != w.dir || w.cfg.Loop.Agent.BB.Thread != currentThread {
				t.Fatal("display label changed loop identity")
			}
			afterControl, err := os.ReadFile(filepath.Join(w.dir, control.FileName))
			if err != nil || !bytes.Equal(beforeControl, afterControl) {
				t.Fatalf("wake changed control/owner record: %v", err)
			}
			if beforeName != nil {
				afterName, err := os.ReadFile(filepath.Join(w.dir, state.DisplayNameName))
				if err != nil || !bytes.Equal(beforeName, afterName) {
					t.Fatalf("wake rewrote naming provenance: %v", err)
				}
			}
		})
	}
}
