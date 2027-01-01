package supervise

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/state"
)

func writeObservedLanes(t *testing.T, dir string, lanes ...nativelane.Lane) {
	t.Helper()
	f := nativelane.File{Version: nativelane.Version, Enabled: true, MaxActive: 2, MaxPerDay: 4, Lanes: lanes}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(nativelane.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nativelane.Dir(dir), "lanes.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAFinishedLaneSendsNothingToAnObservedSession(t *testing.T) {
	settled := t0.Add(-time.Hour)
	lane := nativelane.Lane{ID: "docs-page", Loop: "example", Route: "lane-docs", Adapter: "claude", SpawnedAt: t0.Add(-2 * time.Hour), State: nativelane.Settled, Outcome: "complete", SettledAt: &settled}
	for name, tc := range map[string]struct {
		send       string
		observed   bool
		wantSends  int
		wantNotice bool
	}{
		"observed, never woken":     {"", true, 0, false},
		"observed, wake only":       {config.SessionpipeSendWakeOnly, true, 1, false},
		"control: an ordinary loop": {"", false, 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, true, false)
			if tc.observed {
				w.cfg.Loop.Agent = config.Agent{Adapter: config.SessionpipeAdapter, Provider: config.SessionpipeAdapter, Group: config.SessionpipeAdapter,
					Sessionpipe: &config.Sessionpipe{Session: "claude-code:example", EventsFile: "/example/events.jsonl", Send: tc.send}}
				w.cfg.Loop.LaneRoutes = []config.LaneRoute{{ID: "lane-docs", Agent: config.Agent{Adapter: "claude", Provider: "claude-code", Claude: &config.Claude{Workdir: "/example/app"}}}}
			}
			if tc.send != "" || !tc.observed {
				w.cfg.Loop.Prompt = "Fictional wake text."
			}
			p := w.primary(decide.Observation{State: decide.Idle})
			writeObservedLanes(t, w.dir, lane)
			for i := range 3 {
				runTick(t, w, t0.Add(time.Duration(i)*3*time.Hour))
			}
			if tc.wantSends == 0 && len(p.sent) != 0 {
				t.Fatalf("sent %q", p.sent)
			}
			if tc.wantSends > 0 && len(p.sent) == 0 {
				t.Fatal("a finished lane stopped every wake")
			}
			noticed := strings.Contains(strings.Join(p.sent, "\n"), "Looptender lane docs-page")
			if noticed != tc.wantNotice {
				t.Fatalf("lane notice sent %v, want %v: %q", noticed, tc.wantNotice, p.sent)
			}
			f, _, err := nativelane.Load(w.dir)
			if err != nil || len(f.Lanes) != 1 {
				t.Fatalf("lanes record: %+v %v", f, err)
			}
			if announced := f.Lanes[0].AnnouncedAt != nil; announced != tc.wantNotice {
				t.Fatalf("announced %v, want %v", announced, tc.wantNotice)
			}
		})
	}
}

func observedWithRequest(t *testing.T, send string) *world {
	t.Helper()
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=Example", "-c", "user.email=person@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "example"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
	w := newWorld(t, true, false)
	w.cfg.Loop.Prompt = ""
	if send != "" {
		w.cfg.Loop.Prompt = "Fictional wake text."
	}
	w.cfg.Loop.Agent = config.Agent{Adapter: config.SessionpipeAdapter, Provider: config.SessionpipeAdapter, Group: config.SessionpipeAdapter,
		Sessionpipe: &config.Sessionpipe{Session: "claude-code:example", EventsFile: "/example/events.jsonl", Send: send}}
	w.cfg.Loop.Progress.Repositories = []string{repo}
	if err := nativelane.Enable(w.dir, 1, 1, "codex"); err != nil {
		t.Fatal(err)
	}
	if err := nativelane.EnsureRequestsDir(w.dir); err != nil {
		t.Fatal(err)
	}
	lane := config.Agent{Adapter: "codex", Provider: "codex", Codex: &config.Codex{Sandbox: "workspace-write", Workdir: repo, CLI: filepath.Join(t.TempDir(), "missing-codex")}}
	if _, err := nativelane.RequestSpawn(nativelane.Request{StateDir: w.dir, Loop: w.cfg.Loop.Name, ID: "docs", Route: state.Primary, Agent: lane,
		Repo: repo, Base: "main", Branch: "lt/docs", PromptText: "Update the example guide.", AllowedRepos: []string{repo}}, t0); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestAClosedChatSendsNothingAndStartsNoLaneUntilItIsOpenedAgain(t *testing.T) {
	admitted := LaneStartAdmitted
	t.Cleanup(func() { LaneStartAdmitted = admitted })
	asked := 0
	LaneStartAdmitted = func() bool { asked++; return false }
	for _, send := range []string{"", config.SessionpipeSendWakeOnly} {
		w := observedWithRequest(t, send)
		p := w.primary(decide.Observation{State: decide.Idle, Gone: true})
		asked = 0
		for i := range 4 {
			res := runTick(t, w, t0.Add(time.Duration(i)*5*time.Minute))
			if res.Action != string(decide.None) || res.Reason != decide.ChatClosedReason {
				t.Fatalf("send %q, check %d of a closed chat: %s (%q)", send, i, res.Action, res.Reason)
			}
		}
		ctl, err := control.Load(w.dir)
		if err != nil || ctl.AwaitingUser || len(p.sent) != 0 || p.stopped != 0 || asked != 0 {
			t.Fatalf("send %q, a closed chat: held %v (%v), sent %q, stopped %d, lane starts considered %d", send, ctl.AwaitingUser, err, p.sent, p.stopped, asked)
		}
		p.obs = decide.Observation{State: decide.Active, AwaitingInput: true}
		runTick(t, w, t0.Add(19*time.Minute))
		if asked != 0 || len(p.sent) != 0 {
			t.Fatalf("waiting for permission: considered %d lane starts, sent %q", asked, p.sent)
		}
		p.obs = decide.Observation{State: decide.Idle}
		runTick(t, w, t0.Add(20*time.Minute))
		if asked == 0 {
			t.Fatalf("send %q, the chat opened again: the requested lane was not considered", send)
		}
		if err := os.RemoveAll(nativelane.RequestsDir(w.dir)); err != nil {
			t.Fatal(err)
		}
		res := runTick(t, w, t0.Add(25*time.Minute))
		if want := map[string]int{"": 0, config.SessionpipeSendWakeOnly: 1}[send]; len(p.sent) != want {
			t.Fatalf("send %q, the chat opened again: %s (%q), sent %q, want %d", send, res.Action, res.Reason, p.sent, want)
		}
	}
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle, Gone: true})
	if res := runTick(t, w, t0); res.Action != string(decide.AwaitUser) || len(p.sent) != 0 {
		t.Fatalf("control: a target that is not observed and is gone: %+v", res)
	}
}

func TestObservedRestrictionSurvivesCloseAndResume(t *testing.T) {
	admitted := LaneStartAdmitted
	t.Cleanup(func() { LaneStartAdmitted = admitted })

	for _, order := range []string{"events first", "legacy closed backlog", "unnamed second end", "limits first", "together", "still closed", "observe only without turn ids"} {
		t.Run(order, func(t *testing.T) {
			LaneStartAdmitted = func() bool { t.Fatal("considered a lane start"); return false }
			send := config.SessionpipeSendWakeOnly
			if order == "observe only without turn ids" {
				send = ""
			}
			w := observedWithRequest(t, send)
			store := filepath.Join(t.TempDir(), "accounts")
			if err := os.Mkdir(store, 0o700); err != nil {
				t.Fatal(err)
			}
			cfg := w.cfg.Loop.Agent.Sessionpipe
			cfg.Session = "codex:example"
			cfg.EventsFile = filepath.Join(w.dir, "events.jsonl")
			cfg.LimitsFile = filepath.Join(w.dir, "limits.jsonl")
			readerDir := t.TempDir()
			a := sessionpipe.New(*cfg, readerDir)
			p := w.primary(decide.Observation{})
			write := func(tier int, count int) {
				t.Helper()
				var lines strings.Builder
				for i, kind := range []string{"session.started", "turn.started", "turn.ended", "session.ended", "session.started", "turn.started", "turn.ended", "session.ended"}[:count] {
					if order == "legacy closed backlog" && tier == 0 && i == 4 {
						lines.WriteString(strings.Repeat(" ", sessionpipe.MaxReadPerCheck) + "\n")
					}
					if order == "unnamed second end" && i == 5 {
						continue
					}
					data := map[string]string{}
					if kind == "turn.ended" {
						data["reason"] = "error"
						if tier == 0 && send != "" && !(order == "unnamed second end" && i == 6) {
							data["turn_id"] = []string{"first", "second"}[i/4]
						}
						if tier == 1 {
							data["error"] = "cyber_policy"
						}
					}
					b, err := json.Marshal(map[string]any{"protocol": 1, "tier": tier, "time": t0.Add(time.Duration(i) * time.Second), "type": kind, "harness": map[string]string{"name": "codex"}, "session": map[string]any{"id": "example", "seq": i + 1}, "data": data})
					if err != nil {
						t.Fatal(err)
					}
					lines.Write(b)
					lines.WriteByte('\n')
				}
				if err := os.WriteFile([]string{cfg.EventsFile, cfg.LimitsFile}[tier], []byte(lines.String()), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			now := t0.Add(time.Minute)
			check := func(held bool) {
				t.Helper()
				a.CheckAt(now)
				obs, err := a.Observe(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				p.obs = obs
				opts := w.opts(now)
				opts.ProviderRestrictionsDir = store
				res, err := Tick(context.Background(), w.cfg, opts)
				if err != nil {
					t.Fatal(err)
				}
				ctl, err := control.Load(w.dir)
				if err != nil || ctl.AwaitingUser != held || len(p.sent) != 0 || p.stopped != 0 {
					t.Fatalf("want held %v, got %v (%v), %s %q, observation %+v, sent %v stopped %d", held, ctl.AwaitingUser, err, res.Action, res.Reason, obs, p.sent, p.stopped)
				}
				now = now.Add(time.Minute)
			}
			switch order {
			case "legacy closed backlog":
				write(0, 4)
				write(1, 2)
				check(false)
				path := filepath.Join(readerDir, sessionpipe.ReadStateFile)
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				var cursor map[string]any
				if err := json.Unmarshal(b, &cursor); err != nil {
					t.Fatal(err)
				}
				cursor["phase"] = "ended"
				delete(cursor, "errorSeq")
				writeRecord(t, path, cursor)
				write(0, 5)
				check(false)
				check(false)
				write(1, 5)
				check(false)
				if p.obs.State != decide.Unknown {
					t.Fatalf("ambiguous old turn: %+v", p.obs)
				}
				write(0, 8)
				write(1, 8)
				check(true)
				return
			case "events first":
				write(0, 4)
				write(1, 2)
				check(false)
				write(0, 5)
				check(false)
			case "limits first":
				write(0, 2)
				write(1, 5)
				a.CheckAt(now)
				if o, err := a.Observe(context.Background()); err != nil || o.State != decide.Active {
					t.Fatalf("before matching turn end: %+v %v", o, err)
				}
			}
			count := 5
			if order == "still closed" {
				count = 4
			}
			write(0, count)
			write(1, count)
			check(true)
			check(true)
			clear := func() {
				t.Helper()
				if _, ok, err := accounts.ClearProviderRestriction(store, config.SessionpipeAdapter); err != nil || !ok {
					t.Fatalf("missing restriction: %v", err)
				}
			}
			clear()
			resume(t, w)
			check(false)
			check(false)
			if _, ok, err := accounts.ClearProviderRestriction(store, config.SessionpipeAdapter); err != nil || ok {
				t.Fatalf("same restriction recorded again: %v", err)
			}
			write(0, 8)
			write(1, 8)
			check(true)
			clear()
		})
	}
}
