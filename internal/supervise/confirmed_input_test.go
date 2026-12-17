package supervise

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func TestBBTickConfirmedChildInput(t *testing.T) {
	const background = `{"id":"thr_work","activity":{"activeBackgroundAgentCount":1}}`
	const question = `{"id":"thr_ask"}`
	const valid = `{"threadId":"thr_ask","status":"pending","payload":"private fixture"}`
	const invalid = `{"threadId":"thr_ask","status":true}`
	const alias = `{"threadId":"thr_ask","\u017ftatus":"pending"}`
	const escaped = `{"thread\u0049d":"thr_ask","statu\u0073":"pend\u0069ng"}`
	for _, tc := range []struct {
		name, children, interactions string
		hold                         bool
	}{
		{"background first", background + "," + question, valid, true},
		{"question first", question + "," + background, valid, true},
		{"mixed input", question, invalid + "," + valid, true},
		{"escaped input beside alias", question, alias + "," + escaped, true},
		{"lookalike pending", question, alias, false},
		{"uppercase beside malformed", question, invalid + `,{"THREADID":"thr_ask","STATUS":"pending"}`, false},
		{"lookalike resolved", question, `{"threadId":"thr_ask","\u017ftatus":"resolved"}`, false},
		{"conflicting alias", question, `{"threadId":"thr_ask","status":"pending","Status":"resolved"}`, false},
		{"malformed only", question, invalid, false},
		{"other thread", question, `{"threadId":"thr_other","status":"pending"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, true, false)
			w.cfg.Loop.Progress.Lanes = true
			w.cfg.Loop.Limits.NoProgressTimeout.Duration = time.Hour
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
					switch strings.Join(args, " ") {
					case "thread show thr_primary --json":
						return []byte(`{"thread":{"id":"thr_primary","status":"idle"}}`), nil
					case "thread list --parent-thread thr_primary --include-hidden --json":
						return []byte("[" + tc.children + "]"), nil
					case "thread show thr_work --json", "thread show thr_ask --json":
						return fmt.Appendf(nil, `{"thread":{"id":%q,"parentThreadId":"thr_primary","status":"idle"}}`, args[2]), nil
					case "thread interactions list thr_ask --json":
						return []byte("[" + tc.interactions + "]"), nil
					case "thread log thr_work --json --after-seq 0 --limit 500":
						<-ctx.Done()
						return nil, ctx.Err()
					case "thread interactions list thr_work --json", "thread interactions list thr_primary --json", "thread log thr_primary --json --after-seq 0 --limit 500":
						return []byte("[]"), nil
					case "concurrency-limit status --json":
						return []byte("{}"), nil
					default:
						t.Fatalf("unexpected BB command %v", args)
						return nil, nil
					}
				}
				opts := w.opts(t0)
				opts.NewAdapter = func(agent config.Agent, dir, _ string) (adapter.Adapter, error) {
					return bb.NewWithRunner(*agent.BB, run).WithStateDir(dir), nil
				}
				res, err := Tick(ctx, w.cfg, opts)
				if err != nil || ctx.Err() != nil {
					t.Fatalf("tick: %v, caller: %v", err, ctx.Err())
				}
				ctl, err := control.Load(w.dir)
				if err != nil || ctl.AwaitingUser != tc.hold {
					t.Fatalf("hold=%v err=%v", ctl.AwaitingUser, err)
				}
				progress, err := state.LoadLaneProgress(w.dir)
				if err != nil || progress == nil || progress.Children != nil || progress.Latest != nil {
					t.Fatalf("incomplete lane progress: %+v err=%v", progress, err)
				}
				if !tc.hold {
					if res.Action != "none" || res.Reason != "child status unverified" || len(w.reports) != 0 {
						t.Fatalf("unexpected action %s (%s), reports %s", res.Action, res.Reason, w.reportTypes())
					}
					return
				}
				if res.Action != "await_user" || w.reportTypes() != "await_user" || fmt.Sprint(w.reports[0].Data["children"]) != "[thr_ask]" {
					t.Fatalf("action %s, reports %+v", res.Action, w.reports)
				}
				if strings.Contains(fmt.Sprint(ctl, res, w.reports), "private fixture") {
					t.Fatal("interaction payload disclosed")
				}
			})
		})
	}
}

func TestBBTickChildListingEvidence(t *testing.T) {
	const flagged = `{"id":"thr_work","hasPendingInteraction":true}`
	const clear = `{"id":"thr_work","hasPendingInteraction":false,"activity":{"activeBackgroundAgentCount":0}}`
	const sparse = `{"id":"thr_work","other":1,"other":2}`
	for _, size := range []int{2, 199, 200} {
		for _, tc := range []struct {
			name, work, pending, delay, action string
			agents                             int
		}{
			{"sparse", sparse, "", "", "wake", 0},
			{"flag alone", flagged, "", "", "none", 0},
			{"malformed flag", `{"id":"thr_work","hasPendingInteraction":"false"}`, "", "thr_work", "none", 0},
			{"agent conflict", clear, "", "thr_ask", "none", 1},
			{"cleared flag", clear, "thr_work", "thr_work", "await_user", 0},
			{"neighbor first", flagged, "thr_ask", "thr_work", "await_user", 0},
			{"neighbor last", flagged, "thr_ask", "thr_ask", "await_user", 0},
		} {
			t.Run(fmt.Sprintf("%d/%s", size, tc.name), func(t *testing.T) {
				w := newWorld(t, true, false)
				w.cfg.Loop.Progress.Lanes = true
				w.cfg.Loop.Limits.NoProgressTimeout.Duration = time.Hour
				rows := []string{tc.work, `{"id":"thr_ask"}`}
				if size == 2 && tc.delay == "thr_work" {
					rows[0], rows[1] = rows[1], rows[0]
				}
				for len(rows) < size {
					rows = append(rows, fmt.Sprintf(`{"id":"thr_example_%d"}`, len(rows)))
				}
				page := []byte("[" + strings.Join(rows, ",") + "]")
				synctest.Test(t, func(t *testing.T) {
					var shows, queries atomic.Int32
					lists, sends := 0, 0
					run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
						switch strings.Join(args, " ") {
						case "thread show thr_primary --json":
							return []byte(`{"thread":{"id":"thr_primary","status":"idle"}}`), nil
						case "thread log thr_primary --json --after-seq 0 --limit 500", "thread interactions list thr_primary --json":
							return []byte("[]"), nil
						case "concurrency-limit status --json", "thread context thr_primary --json":
							return []byte("{}"), nil
						}
						switch args[1] {
						case "list":
							lists++
							return page, nil
						case "show":
							shows.Add(1)
							agents := 0
							if args[2] == "thr_work" {
								agents = tc.agents
							}
							return fmt.Appendf(nil, `{"thread":{"id":%q,"parentThreadId":"thr_primary","status":"idle","activeBackgroundAgentCount":%d}}`, args[2], agents), nil
						case "interactions":
							if args[3] == tc.delay {
								time.Sleep(100 * time.Millisecond)
							}
							queries.Add(1)
							if args[3] == tc.pending {
								return fmt.Appendf(nil, `[{"threadId":%q,"status":"pending"}]`, args[3]), nil
							}
							return []byte("[]"), nil
						case "tell":
							sends++
							return []byte(`{"ok":true}`), nil
						}
						t.Errorf("unexpected call %v", args)
						return nil, fmt.Errorf("unexpected call")
					}
					opts := w.opts(t0)
					opts.NewAdapter = func(agent config.Agent, dir, _ string) (adapter.Adapter, error) {
						return bb.NewWithRunner(*agent.BB, run).WithStateDir(dir), nil
					}
					res, err := Tick(context.Background(), w.cfg, opts)
					if err != nil || res.Action != tc.action {
						t.Fatalf("action=%s reason=%s err=%v", res.Action, res.Reason, err)
					}
					ctl, err := control.Load(w.dir)
					if err != nil || ctl.AwaitingUser != (tc.pending != "") {
						t.Fatalf("hold=%t err=%v", ctl.AwaitingUser, err)
					}
					if tc.pending != "" && (w.reportTypes() != "await_user" || fmt.Sprint(w.reports[0].Data["children"]) != "["+tc.pending+"]") {
						t.Errorf("reports=%v", w.reports)
					}
					progress, err := state.LoadLaneProgress(w.dir)
					complete := tc.action == "wake" && size < 200
					if err != nil || progress == nil || (progress.Children != nil) != complete || progress.Latest != nil {
						t.Fatalf("progress=%+v err=%v", progress, err)
					}
					wantLists, wantSends := 1, 0
					if tc.action == "wake" {
						wantSends = 1
						if size == 200 {
							wantLists++
						}
					}
					if lists != wantLists || int(shows.Load()) != size || int(queries.Load()) != size || sends != wantSends {
						t.Fatalf("list/show/interactions/send=%d/%d/%d/%d", lists, shows.Load(), queries.Load(), sends)
					}
				})
			})
		}
	}
}

func TestBBTickMalformedSiblingDeadline(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		workFirst, timely, stop bool
	}{
		{"input before slow read", false, false, false},
		{"slow lane listed first", true, false, false},
		{"both questions confirmed", true, true, false},
		{"stop wins", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, true, false)
			if tc.stop {
				if _, err := control.Update(w.dir, func(f *control.File) { f.Stop, f.Paused = true, true }); err != nil {
					t.Fatal(err)
				}
			}
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				questions, stops := 0, 0
				run := func(c context.Context, _ string, args ...string) ([]byte, error) {
					switch strings.Join(args, " ") {
					case "thread show thr_primary --json":
						return []byte(`{"thread":{"id":"thr_primary","status":"active"}}`), nil
					case "thread list --parent-thread thr_primary --include-hidden --json":
						if tc.workFirst {
							return []byte(`[{"id":"thr_work"},{"id":"thr_ask"}]`), nil
						}
						return []byte(`[{"id":"thr_ask"},{"id":"thr_work"}]`), nil
					case "thread show thr_ask --json":
						return []byte(`{"thread":{"id":"thr_ask","parentThreadId":"thr_primary","status":"idle"}}`), nil
					case "thread show thr_work --json":
						return []byte(`{"thread":{"id":"thr_work","parentThreadId":"thr_primary","status":false}}`), nil
					case "thread interactions list thr_work --json", "thread interactions list thr_ask --json":
						questions++
						if args[3] == "thr_work" && !tc.timely {
							<-c.Done()
							time.Sleep(100 * time.Millisecond)
							return nil, c.Err()
						}
						return fmt.Appendf(nil, `[{"threadId":%q,"status":"pending"}]`, args[3]), nil
					case "thread stop thr_primary --json":
						stops++
						return []byte(`{"ok":true}`), nil
					case "concurrency-limit status --json":
						return []byte("{}"), nil
					}
					t.Errorf("unexpected call %v", args)
					return nil, fmt.Errorf("unexpected call")
				}
				opts := w.opts(t0)
				opts.NewAdapter = func(agent config.Agent, dir, _ string) (adapter.Adapter, error) {
					return bb.NewWithRunner(*agent.BB, run).WithStateDir(dir), nil
				}
				res, err := Tick(ctx, w.cfg, opts)
				ctl, loadErr := control.Load(w.dir)
				if err != nil || loadErr != nil || ctx.Err() != nil || questions != 2 || ctl.AwaitingUser == tc.stop {
					t.Fatalf("tick=%v load=%v caller=%v questions=%d hold=%v", err, loadErr, ctx.Err(), questions, ctl.AwaitingUser)
				}
				if tc.stop {
					if res.Action != "stop" || stops != 1 {
						t.Fatalf("action=%s stops=%d", res.Action, stops)
					}
					return
				}
				want := "[thr_ask]"
				if tc.timely {
					want = "[thr_ask thr_work]"
				}
				if stops != 0 || res.Action != "await_user" || w.reportTypes() != "await_user" || fmt.Sprint(w.reports[0].Data["children"]) != want {
					t.Fatalf("action=%s stops=%d reports=%v", res.Action, stops, w.reports)
				}
			})
		})
	}
}
