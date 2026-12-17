package supervise

import (
	"context"
	"fmt"
	"strings"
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
