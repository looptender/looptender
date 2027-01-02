package nativelane

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

func providerWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestProviderLaneStartAndSecondLimit(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		f, l, cfg, now := providerFixture(t, reverse)
		dir := cfg.Loop.StateDir
		clock := func() time.Time { return now }
		check := func(file File, source Lane) (ProviderPlan, bool) {
			return file.PlanProviderMove(source, cfg, "next", config.LaneBounds{}, now, 0, nil)
		}
		plan, ok := check(f, l)
		if !ok {
			t.Fatal("no plan")
		}
		providerWrite(t, HandoffPath(dir, l.ID), "earlier result")
		original := TurnDir(dir, l.ID)
		providerWrite(t, filepath.Join(original, "stderr"), "example private output")
		starts := 0
		start := func(_ context.Context, a config.Agent, path, prompt string, guard func() bool) error {
			stored, _, err := Load(dir)
			if err != nil || stored.Version != VersionWithProviderStart || stored.Lanes[0].State != Unknown || stored.Lanes[0].ProviderChange().FromSession != l.SessionID || SpawnedSince(stored, now.Add(-24*time.Hour)) != 2 {
				t.Fatal("not reserved", err)
			}
			if !guard() || path == original || !strings.Contains(prompt, "unfinished work") || !strings.Contains(prompt, "Fictional brief: update the example docs page.") || strings.Contains(prompt, "private output") || strings.Contains(prompt, l.SessionID) || strings.Contains(prompt, "earlier result") {
				t.Fatal("wrong start")
			}
			if a.Adapter == l.Adapter || routeEnvironment(a)[EnvHandoff] != HandoffPath(dir, l.ID) || a.Codex != nil && a.Codex.Workdir != l.Worktree || a.Claude != nil && a.Claude.Workdir != l.Worktree {
				t.Fatal("wrong destination")
			}
			starts++
			if err := os.Mkdir(path, 0700); err != nil {
				return err
			}
			const session = "00000000-0000-4000-8000-000000000002"
			out := `{"type":"thread.started","thread_id":"` + session + `"}
{"type":"turn.failed","error":{"code":"usage_limit_reached","status":429}}`
			if a.Adapter == "claude" {
				out = `{"type":"result","subtype":"success","is_error":true,"api_error_status":429,"api_error":"usage_limit_reached","session_id":"` + session + `"}`
			}
			for name, value := range map[string]string{"run.json": `{"startedAt":"2030-01-03T12:01:00Z"}`, "exit": "1", "session": session, "stdout": out} {
				providerWrite(t, filepath.Join(path, name), value)
			}
			return nil
		}
		charged, err := MoveProvider(t.Context(), dir, l, plan, clock, check, start, nil)
		if !charged || err != nil || starts != 1 {
			t.Fatal(charged, err, starts)
		}
		if b, err := os.ReadFile(filepath.Join(original, "session")); err != nil || string(b) != l.SessionID {
			t.Fatal("old session changed")
		}
		if b, err := os.ReadFile(filepath.Join(OutDir(dir, l.ID), archiveName(0))); err != nil || string(b) != "earlier result" {
			t.Fatal("lost handoff")
		}
		s, err := Settle(t.Context(), dir, RouteResolver(cfg), now.Add(time.Hour), true)
		if err != nil || len(s.Unannounced) != 1 {
			t.Fatal(err, s)
		}
		done := s.Unannounced[0]
		if done.Limit == nil || !done.Limit.Final || done.SessionID == l.SessionID || done.Adapter != plan.Agent.Adapter || !strings.Contains(NoticeLine(done, "example.yaml", dir), "held at another usage limit") || !RecordStatus(dir, l.ID).Written {
			t.Fatal("wrong final result", done, RecordStatus(dir, l.ID))
		}
		if charged, _ := MoveProvider(t.Context(), dir, l, plan, clock, check, start, nil); charged || starts != 1 {
			t.Fatal("started twice")
		}
	}
}

func TestProviderLaneChecksAgainBeforeStart(t *testing.T) {
	for _, why := range []string{"stop", "pause", "hold", "late saved stop", "lane stop", "task", "worktree", "handoff", "rule", "ceiling", "caps", "session", "turn", "unknown"} {
		t.Run(why, func(t *testing.T) {
			f, l, cfg, now := providerFixture(t, false)
			dir := cfg.Loop.StateDir
			bounds := config.LaneBounds{}
			check := func(file File, source Lane) (ProviderPlan, bool) {
				return file.PlanProviderMove(source, cfg, "next", bounds, now, 0, nil)
			}
			plan, ok := check(f, l)
			if !ok {
				t.Fatal("missing plan")
			}
			clock := func() time.Time { return now }
			attempts := 0
			reads := 0
			saved := func(f *control.File) error {
				if why == "late saved stop" && attempts > 0 {
					reads++
					f.Stop = reads > 1
				}
				return nil
			}
			start := func(_ context.Context, _ config.Agent, path, _ string, guard func() bool) error {
				attempts++
				switch why {
				case "stop", "pause", "hold":
					if err := control.Save(dir, control.File{Enabled: true, Stop: why == "stop", Paused: why == "pause", AwaitingUser: why == "hold"}); err != nil {
						t.Fatal(err)
					}
				case "lane stop":
					providerWrite(t, filepath.Join(TurnDir(dir, l.ID), "stop-request.json"), "{}")
				case "task":
					providerWrite(t, filepath.Join(LaneDir(dir, l.ID), PromptName), "changed")
				case "worktree":
					providerWrite(t, filepath.Join(l.Worktree, ".git"), "gitdir: elsewhere")
				case "handoff":
					providerWrite(t, HandoffPath(dir, l.ID), "another result")
				case "rule":
					cfg.FallbackSet.Candidates[0].Lanes = config.LanesStay
				case "ceiling":
					bounds.Ceiling = "low"
				case "caps":
					if err := update(dir, func(f *File) (bool, error) { f.MaxPerDay = 1; return true, nil }); err != nil {
						t.Fatal(err)
					}
				case "session":
					providerWrite(t, filepath.Join(TurnDir(dir, l.ID), "session"), "00000000-0000-4000-8000-000000000003")
				case "turn":
					providerWrite(t, filepath.Join(TurnDir(dir, l.ID), "run.json"), `{"startedAt":"2030-01-03T11:03:00Z"}`)
				case "unknown":
					if !guard() {
						t.Fatal("expected permission")
					}
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
					providerWrite(t, filepath.Join(path, "session"), "00000000-0000-4000-8000-000000000003")
					return errors.New("outcome unknown")
				}
				if guard() {
					t.Fatal("allowed after change")
				}
				return ErrMoveHeld
			}
			if charged, err := MoveProvider(t.Context(), dir, l, plan, clock, check, start, saved); !charged || err == nil || attempts != 1 {
				t.Fatal(charged, err, attempts)
			}
			restoreMoveFolder(t, dir)
			if _, err := Settle(t.Context(), dir, RouteResolver(cfg), now.Add(time.Hour), true); err != nil {
				t.Fatal(err)
			}
			got, _, err := Load(dir)
			if err != nil || got.Lanes[0].State != Unknown || len(got.Lanes[0].Moves) != 1 || got.Lanes[0].Moves[0].Started {
				t.Fatal("lost unknown reservation", err)
			}
			if charged, _ := MoveProvider(t.Context(), dir, l, plan, clock, check, start, nil); charged || attempts != 1 {
				t.Fatal("retried")
			}
		})
	}
}

func TestProviderLaneRecoversOnlyBeforeReservation(t *testing.T) {
	for _, at := range []string{"pending", "archived", "off", "reserved"} {
		t.Run(at, func(t *testing.T) {
			f, l, cfg, now := providerFixture(t, false)
			dir := cfg.Loop.StateDir
			check := func(file File, source Lane) (ProviderPlan, bool) {
				return file.PlanProviderMove(source, cfg, "next", config.LaneBounds{}, now, 0, nil)
			}
			plan, ok := check(f, l)
			if !ok {
				t.Fatal("missing plan")
			}
			providerWrite(t, HandoffPath(dir, l.ID), "old handoff")
			if err := f.prepareMove(dir, 0, plan.Pending); err != nil {
				t.Fatal(err)
			}
			if at != "pending" {
				if err := archiveHandoff(dir, f.Lanes[0]); err != nil {
					t.Fatal(err)
				}
			}
			if at == "reserved" {
				f.Lanes[0] = f.Lanes[0].reserveProvider(plan, now)
				if err := save(dir, f); err != nil {
					t.Fatal(err)
				}
			}
			restoreMoveFolder(t, dir)
			current, _, err := Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			if at == "off" {
				cfg.FallbackSet.Candidates[0].Disabled = true
			}
			starts := 0
			start := func(_ context.Context, _ config.Agent, _, _ string, guard func() bool) error {
				if !guard() {
					return ErrMoveHeld
				}
				starts++
				return nil
			}
			charged, err := MoveProvider(t.Context(), dir, current.Lanes[0], plan, func() time.Time { return now }, check, start, nil)
			want := at == "pending" || at == "archived"
			if charged != want || (err == nil) != want || (starts == 1) != want {
				t.Fatal(charged, err, starts)
			}
			got, _, err := Load(dir)
			if err != nil || len(got.Lanes[0].Moves) > 1 || at == "reserved" && got.Lanes[0].State != Unknown {
				t.Fatal(err, got)
			}
			if b, err := os.ReadFile(filepath.Join(OutDir(dir, l.ID), archiveName(0))); err != nil || string(b) != "old handoff" {
				t.Fatal("lost result")
			}
		})
	}
}

func TestProviderLaneStopBeforeReservation(t *testing.T) {
	for _, why := range []string{"pause", "hold", "stop", "lane stop"} {
		t.Run(why, func(t *testing.T) {
			f, l, cfg, now := providerFixture(t, false)
			dir := cfg.Loop.StateDir
			check := func(file File, source Lane) (ProviderPlan, bool) {
				return file.PlanProviderMove(source, cfg, "next", config.LaneBounds{}, now, 0, nil)
			}
			plan, ok := check(f, l)
			if !ok {
				t.Fatal("missing plan")
			}
			if why == "lane stop" {
				providerWrite(t, filepath.Join(TurnDir(dir, l.ID), "stop-request.json"), "{}")
			} else if err := control.Save(dir, control.File{Enabled: true, Paused: why == "pause", Stop: why == "stop", AwaitingUser: why == "hold"}); err != nil {
				t.Fatal(err)
			}
			start := func(context.Context, config.Agent, string, string, func() bool) error {
				t.Fatal("attempt after stop")
				return nil
			}
			if charged, err := MoveProvider(t.Context(), dir, l, plan, func() time.Time { return now }, check, start, nil); charged || !errors.Is(err, ErrMoveHeld) {
				t.Fatal(charged, err)
			}
			stored, _, err := Load(dir)
			if err != nil || len(stored.Lanes[0].Moves) != 0 || stored.Lanes[0].PendingMove != nil {
				t.Fatal("charged after stop", err)
			}
		})
	}
}
