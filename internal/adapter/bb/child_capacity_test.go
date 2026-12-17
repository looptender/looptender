package bb

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

type capacityCase struct {
	name, first, proof string
	fault              string
	waiting            bool
	want               decide.Action
	reason             string
}

func TestChildCapacityWake(t *testing.T) {
	rows := make([]string, 201)
	for i := range rows {
		rows[i] = fmt.Sprintf(`{"id":"thr_example_%d"}`, i+1)
	}
	page := func(rows []string) string { return "[" + strings.Join(rows, ",") + "]" }
	replaceFirst := func(row string) string { return "[" + row + "," + strings.Join(rows[1:200], ",") + "]" }
	full := page(rows[:200])
	short := page(rows[:199])
	overflow := page(rows)
	reversed := slices.Clone(rows[:200])
	slices.Reverse(reversed)
	duplicate := replaceFirst(rows[1])
	background := replaceFirst(`{"id":"thr_example_1","activity":{"activeWorkflowCount":1}}`)
	agent := replaceFirst(`{"id":"thr_example_1","activity":{"activeBackgroundAgentCount":1}}`)
	clearFlag := replaceFirst(`{"id":"thr_example_1","hasPendingInteraction":false}`)
	flagged := replaceFirst(`{"id":"thr_example_1","hasPendingInteraction":true}`)
	detailed := replaceFirst(`{"id":"thr_example_1","parentThreadId":"thr_parent","status":"idle","archivedAt":null,"deletedAt":null,"hasPendingInteraction":false,"activity":{"activeBackgroundAgentCount":0,"activeBackgroundCommandCount":0,"activeWorkflowCount":0}}`)
	drop := func(field string) string { return strings.Replace(detailed, field, "", 1) }
	sparseShort := strings.Replace(short, rows[0], `{"id":"thr_example_1","hasPendingInteraction":true}`, 1)
	ambiguousFlag := replaceFirst(`{"id":"thr_example_1","hasPendingInteraction":true,"hasPendingInteraction":false}`)
	ambiguousID := replaceFirst(`{"id":"thr_example_201","id":"thr_example_1"}`)
	malformedID := replaceFirst(`{"id":1,"id":"thr_example_1"}`)
	metadata := replaceFirst(`{"id":"thr_example_1","other":{"status":"active","status":"idle"},"other":"private-example-marker","activity":{"activePlanModeCount":1,"activePlanModeCount":0}}`)
	zeroFlow := replaceFirst(`{"id":"thr_example_1","activity":{"activeWorkflowCount":0}}`)
	shortAlias := strings.Replace(short, rows[0], `{"id":"thr_example_1","Status":"active","status":"idle"}`, 1)
	const unknown = "child status unverified"
	const pending = "children waiting on a person (pending interaction): thr_example_200"
	for _, tc := range []capacityCase{
		{"below", short, "", "", false, decide.Wake, "idle"},
		{"full reordered", full, page(reversed), "", false, decide.Wake, "idle"},
		{"stable background counts", background, background, "", false, decide.Wake, "idle"},
		{"stable detailed", detailed, detailed, "zero agents", false, decide.Wake, "idle"},
		{"sparse with show zero", full, full, "zero agents", false, decide.Wake, "idle"},
		{"sparse below capacity", short, "", "zero agents", false, decide.Wake, "idle"},
		{"unlisted agent below capacity", short, "", "one agent", false, decide.None, unknown},
		{"pending conflict below capacity", sparseShort, "", "", false, decide.None, unknown},
		{"recovery below capacity", sparseShort, "", "parent error", false, decide.Reprompt, "error: unknown"},
		{"pending flag appeared", clearFlag, flagged, "", false, decide.None, unknown},
		{"pending flag conflict", flagged, "", "", false, decide.None, unknown},
		{"pending flag malformed", clearFlag, replaceFirst(`{"id":"thr_example_1","hasPendingInteraction":"false"}`), "", false, decide.None, unknown},
		{"pending flag dropped", clearFlag, full, "", false, decide.None, unknown},
		{"detailed to ID only", detailed, full, "", false, decide.None, unknown},
		{"status dropped", detailed, drop(`"status":"idle",`), "", false, decide.None, unknown},
		{"parent dropped", detailed, drop(`"parentThreadId":"thr_parent",`), "", false, decide.None, unknown},
		{"archive field dropped", detailed, drop(`"archivedAt":null,`), "", false, decide.None, unknown},
		{"delete field dropped", detailed, drop(`"deletedAt":null,`), "", false, decide.None, unknown},
		{"zero workflows dropped", detailed, drop(`,"activeWorkflowCount":0`), "", false, decide.None, unknown},
		{"zero commands dropped", detailed, drop(`"activeBackgroundCommandCount":0,`), "", false, decide.None, unknown},
		{"zero agents dropped", detailed, drop(`"activeBackgroundAgentCount":0,`), "zero agents", false, decide.None, unknown},
		{"activity added", full, replaceFirst(`{"id":"thr_example_1","activity":{}}`), "", false, decide.None, unknown},
		{"show agent matches", agent, agent, "one agent", false, decide.Wake, "idle"},
		{"show agent disappeared", agent, "", "zero agents", false, decide.None, unknown},
		{"show agent conflict", detailed, "", "one agent", false, decide.None, unknown},
		{"show agent malformed", detailed, "", "invalid agents", false, decide.None, unknown},
		{"ambiguous first flag", ambiguousFlag, "", "", false, decide.None, unknown},
		{"ambiguous second flag", clearFlag, ambiguousFlag, "", false, decide.None, unknown},
		{"reversed flag", clearFlag, replaceFirst(`{"id":"thr_example_1","hasPendingInteraction":false,"hasPendingInteraction":true}`), "", false, decide.None, unknown},
		{"aliased flag", clearFlag, replaceFirst(`{"id":"thr_example_1","hasPendingInteraction":true,"HasPendingInteraction":false}`), "", false, decide.None, unknown},
		{"alias alone", clearFlag, replaceFirst(`{"id":"thr_example_1","HasPendingInteraction":false}`), "", false, decide.None, unknown},
		{"duplicate status", detailed, strings.Replace(detailed, `"status":`, `"status":"active","status":`, 1), "", false, decide.None, unknown},
		{"escaped duplicate", detailed, strings.Replace(detailed, `"status":`, `"\u0073tatus":"idle","status":`, 1), "", false, decide.None, unknown},
		{"duplicate workflow", zeroFlow, replaceFirst(`{"id":"thr_example_1","activity":{"activeWorkflowCount":1,"activeWorkflowCount":0}}`), "", false, decide.None, unknown},
		{"duplicate activity", zeroFlow, replaceFirst(`{"id":"thr_example_1","activity":{},"activity":{"activeWorkflowCount":0}}`), "", false, decide.None, unknown},
		{"aliased workflow", zeroFlow, replaceFirst(`{"id":"thr_example_1","activity":{"ActiveWorkflowCount":0}}`), "", false, decide.None, unknown},
		{"ambiguous first ID beside pending", ambiguousID, "", "", true, decide.AwaitUser, pending},
		{"malformed first ID beside pending", malformedID, "", "", true, decide.AwaitUser, pending},
		{"ambiguous first flag beside pending", ambiguousFlag, "", "", true, decide.AwaitUser, pending},
		{"show duplicate count", full, "", "duplicate agents", false, decide.None, unknown},
		{"show alias count", full, "", "aliased agents", false, decide.None, unknown},
		{"show duplicate status", full, "", "duplicate status", false, decide.None, unknown},
		{"show conflicting status", full, "", "conflicting status", false, decide.None, unknown},
		{"show duplicate envelope", full, "", "duplicate thread", false, decide.None, unknown},
		{"show duplicate parent beside pending", full, "", "duplicate parent", true, decide.AwaitUser, pending},
		{"show duplicate count with confirmed input", full, "", "pending duplicate agents", true, decide.AwaitUser, pending},
		{"unknown metadata", metadata, metadata, "metadata", false, decide.Wake, "idle"},
		{"alias below capacity", shortAlias, "", "", false, decide.None, unknown},
		{"duplicate agents below capacity", short, "", "duplicate agents", false, decide.None, unknown},
		{"oversized first", overflow, "", "", false, decide.None, unknown},
		{"overflow", full, overflow, "", false, decide.None, unknown},
		{"shorter", full, short, "", false, decide.None, unknown},
		{"replaced", full, replaceFirst(rows[200]), "", false, decide.None, unknown},
		{"duplicate first", duplicate, "", "", false, decide.None, unknown},
		{"duplicate proof", full, duplicate, "", false, decide.None, unknown},
		{"missing ID", full, replaceFirst(`{}`), "", false, decide.None, unknown},
		{"wrong parent", full, replaceFirst(`{"id":"thr_example_1","parentThreadId":"thr_elsewhere"}`), "", false, decide.None, unknown},
		{"reparented at show", full, "", "moved", false, decide.None, unknown},
		{"changed status", full, replaceFirst(`{"id":"thr_example_1","status":"active"}`), "", false, decide.None, unknown},
		{"new background work", full, background, "", false, decide.None, unknown},
		{"background work ended", background, full, "", false, decide.None, unknown},
		{"invalid activity", full, replaceFirst(`{"id":"thr_example_1","activity":{"activeWorkflowCount":"1"}}`), "", false, decide.None, unknown},
		{"null count", full, replaceFirst(`{"id":"thr_example_1","activity":{"activeWorkflowCount":null}}`), "", false, decide.None, unknown},
		{"archived", full, replaceFirst(`{"id":"thr_example_1","archivedAt":123}`), "", false, decide.None, unknown},
		{"invalid JSON", full, "[", "", false, decide.None, unknown},
		{"unsupported limit", full, full, "error", false, decide.None, unknown},
		{"expired", full, full, "timeout", false, decide.None, unknown},
		{"pending skips proof", full, "", "", true, decide.AwaitUser, pending},
		{"confirmed despite clear flag", strings.Replace(full, rows[199], `{"id":"thr_example_200","hasPendingInteraction":false}`, 1), "", "", true, decide.AwaitUser, pending},
		{"pending before cleanup", background, "", "delayed cleanup", true, decide.AwaitUser, pending + ", thr_example_3"},
		{"pending at caller deadline", full, "", "short deadline", true, decide.AwaitUser, pending},
		{"pending beside unknown", full, "", "unreadable", true, decide.AwaitUser, pending},
		{"error recovery", full, overflow, "parent error", false, decide.Reprompt, "error: unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wantShows, wantLogs := 200, 0
				switch tc.first {
				case short, sparseShort, shortAlias, duplicate, ambiguousID, malformedID:
					wantShows = 199
				case overflow:
					wantShows = 0
				case background, agent:
					if !tc.waiting {
						wantLogs = 1
					}
				}
				o := tc.observe(t, wantShows, wantLogs)
				in := decide.Input{Obs: o, Control: decide.Control{Enabled: true}, InWindow: true, SinceWake: time.Hour, MaxReprompts: 2}
				d := decide.Decide(in)
				if d.Action != tc.want || d.Reason != tc.reason || decide.OrdinaryIdleWake(d) != (tc.want == decide.Wake) {
					t.Errorf("decision %s %q, want %s %q", d.Action, d.Reason, tc.want, tc.reason)
				}
				if o.ChildrenUnverified != (tc.want != decide.Wake) || o.DirectChildren.Complete != (tc.first == short && tc.want == decide.Wake) {
					t.Errorf("unverified=%t complete=%t states=%d", o.ChildrenUnverified, o.DirectChildren.Complete, len(o.DirectChildren.States))
				}
				if !tc.waiting && (len(o.AwaitingChildren) != 0 || o.DirectChildren.States["thr_example_1"].PendingInteraction) {
					t.Error("unconfirmed interaction triggered escalation")
				}
				if tc.waiting {
					if !o.DirectChildren.States["thr_example_200"].PendingInteraction || tc.fault == "delayed cleanup" && !o.DirectChildren.States["thr_example_3"].PendingInteraction {
						t.Error("lost verified pending input")
					}
					in.Control.Paused = true
					if d := decide.Decide(in); d.Action != decide.None || d.Reason != "paused" {
						t.Errorf("pause lost: %+v", d)
					}
					in.Control.Stop = true
					if d := decide.Decide(in); d.Action != decide.None || d.Reason != "stop requested; session not running" {
						t.Errorf("stop lost: %+v", d)
					}
				}
			})
		})
	}
}

func (tc capacityCase) observe(t *testing.T, wantShows, wantLogs int) decide.Observation {
	t.Helper()
	var mu sync.Mutex
	var deadline time.Time
	var lists, logs int
	shows, queries := map[string]bool{}, map[string]bool{}
	wantQueries := wantShows
	if tc.fault == "moved" || tc.fault == "duplicate thread" || tc.fault == "duplicate parent" {
		wantQueries--
	}
	a := NewWithRunner(config.BB{Thread: "thr_parent"}, func(ctx context.Context, stdin string, args ...string) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		if stdin != "" {
			t.Error("unexpected input")
		}
		cmd := strings.Join(args, " ")
		switch cmd {
		case "thread show thr_parent --json":
			if tc.fault == "parent error" {
				return []byte(`{"thread":{"status":"error"}}`), nil
			}
			return []byte(`{"thread":{"status":"idle"}}`), nil
		case "thread log thr_parent --json --after-seq 0 --limit 500", "thread interactions list thr_parent --json":
			return []byte("[]"), nil
		}
		until, ok := ctx.Deadline()
		if !ok || !deadline.IsZero() && !until.Equal(deadline) || time.Until(until) > 30*time.Second {
			t.Error("missing or changed discovery deadline")
		}
		deadline = until
		switch cmd {
		case "thread list --parent-thread thr_parent --include-hidden --json":
			lists++
			time.Sleep(10 * time.Millisecond)
			return []byte(tc.first), nil
		case "thread list --parent-thread thr_parent --include-hidden --limit 201 --json":
			lists++
			if len(queries) != wantQueries || logs != wantLogs {
				t.Error("second listing ran before lane checks finished")
			}
			switch tc.fault {
			case "delayed cleanup":
				<-ctx.Done()
				time.Sleep(100 * time.Millisecond)
			case "timeout", "short deadline":
				<-ctx.Done()
			case "error":
				return []byte(tc.proof), errors.New("unsupported flag")
			}
			if tc.proof == "" {
				return []byte(tc.first), nil
			}
			return []byte(tc.proof), nil
		case "thread log thr_example_1 --json --after-seq 0 --limit 500":
			logs++
			return []byte("[]"), nil
		}
		if len(args) == 4 && cmd == "thread show "+args[2]+" --json" {
			id := args[2]
			if id == "thr_example_201" || shows[id] || !strings.Contains(tc.first, `"id":"`+id+`"`) {
				t.Errorf("duplicate or unlisted show %s", id)
			}
			shows[id] = true
			parent := "thr_parent"
			if tc.fault == "moved" && id == "thr_example_1" {
				parent = "thr_other"
			}
			extra := ""
			if id == "thr_example_1" {
				switch tc.fault {
				case "duplicate agents":
					extra = `,"activeBackgroundAgentCount":1,"activeBackgroundAgentCount":0`
				case "aliased agents":
					extra = `,"ActiveBackgroundAgentCount":0`
				case "duplicate status":
					extra = `,"status":"idle"`
				case "conflicting status":
					extra = `,"Status":"active"`
				case "duplicate parent":
					extra = `,"parentThreadId":"thr_parent"`
				case "duplicate thread":
					return []byte(`{"thread":{},"thread":{"id":"thr_example_1","parentThreadId":"thr_parent","status":"idle"}}`), nil
				case "metadata":
					extra = `,"other":{"id":"private-example-marker","id":"ignored"},"other":42`
				case "zero agents":
					extra = `,"activeBackgroundAgentCount":0`
				case "one agent":
					extra = `,"activeBackgroundAgentCount":1`
				case "invalid agents":
					extra = `,"activeBackgroundAgentCount":null`
				}
			}
			if tc.fault == "pending duplicate agents" && id == "thr_example_200" {
				extra = `,"activeBackgroundAgentCount":1,"activeBackgroundAgentCount":0`
			}
			return fmt.Appendf(nil, `{"thread":{"id":%q,"parentThreadId":%q,"status":"idle"%s}}`, id, parent, extra), nil
		}
		if len(args) == 5 && cmd == "thread interactions list "+args[3]+" --json" {
			id := args[3]
			if !shows[id] || queries[id] {
				t.Errorf("unexpected interaction read %s", id)
			}
			queries[id] = true
			if tc.fault == "delayed cleanup" && id == "thr_example_3" {
				return []byte(`[{"threadId":"thr_example_3","status":"pending"}]`), nil
			}
			if tc.waiting && id == "thr_example_200" {
				return []byte(`[{"threadId":"thr_example_200","status":"pending"}]`), nil
			}
			if tc.fault == "unreadable" && id == "thr_example_1" {
				return []byte("null"), nil
			}
			return []byte("[]"), nil
		}
		t.Errorf("unexpected command %s", cmd)
		return nil, errors.New("unexpected command")
	})
	ctx := context.Background()
	if tc.fault == "delayed cleanup" {
		a.Timeout = 450 * time.Millisecond
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 500*time.Millisecond)
		defer cancel()
	}
	if tc.fault == "short deadline" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
	}
	o, err := a.Observe(ctx)
	if ctx.Err() != nil {
		t.Error("verification exhausted the caller's deadline with input already pending")
	}
	if err != nil || o.DirectChildren == nil {
		t.Fatalf("missing observation: %v", err)
	}
	wantLists := 1
	if tc.proof != "" {
		wantLists++
	}
	if len(o.DirectChildren.States) != wantQueries || logs != wantLogs {
		t.Errorf("states/logs %d/%d, want %d/%d", len(o.DirectChildren.States), logs, wantQueries, wantLogs)
	}
	if lists != wantLists || len(shows) != wantShows || len(queries) != wantQueries {
		t.Errorf("list/show/interactions %d/%d/%d, want %d/%d/%d", lists, len(shows), len(queries), wantLists, wantShows, wantQueries)
	}
	return o
}
