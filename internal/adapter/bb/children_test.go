package bb

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

func childShow(status string) string {
	return fmt.Sprintf(`{"thread":{"id":"thr_child","parentThreadId":"thr_example123","status":%q,"title":"private fixture text"}}`, status)
}

func TestChildWorkVerifiesIdentityAndRelationship(t *testing.T) {
	for _, tc := range []struct {
		name, list, show string
		fail             bool
		active           int
		unknown          bool
	}{
		{"active", `[{"id":"thr_child"}]`, childShow("active"), false, 1, false},
		{"finished", `[{"id":"thr_child"}]`, childShow("idle"), false, 0, false},
		{"failed", `[{"id":"thr_child"}]`, childShow("error"), false, 0, false},
		{"starting", `[{"id":"thr_child"}]`, childShow("starting"), false, 0, false},
		{"no_children", `[]`, "", false, 0, false},
		{"duplicate", `[{"id":"thr_child"},{"id":"thr_child"}]`, childShow("active"), false, 1, false},
		{"reparented", `[{"id":"thr_child"}]`, strings.Replace(childShow("active"), "thr_example123", "thr_other", 1), false, 0, false},
		{"no_parent", `[{"id":"thr_child"}]`, strings.Replace(childShow("active"), `"thr_example123"`, `null`, 1), false, 0, false},
		{"missing_parent_field", `[{"id":"thr_child"}]`, `{"thread":{"id":"thr_child","status":"active"}}`, false, 0, true},
		{"mismatched_id", `[{"id":"thr_child"}]`, strings.Replace(childShow("active"), "thr_child", "thr_other", 1), false, 0, true},
		{"gone", `[{"id":"thr_child"}]`, `{"ok":false,"error":{"code":"thread_not_found","message":"private fixture text"}}`, true, 0, false},
		{"command_failure", `[{"id":"thr_child"}]`, childShow("idle"), true, 0, true},
		{"error_envelope", `[{"id":"thr_child"}]`, `{"ok":false,"error":{"code":"unavailable"}}`, false, 0, true},
		{"invalid_show", `[{"id":"thr_child"}]`, `private fixture text`, false, 0, true},
		{"unknown_status", `[{"id":"thr_child"}]`, childShow("private fixture text"), false, 0, true},
		{"null_list", `null`, "", false, 0, true},
		{"envelope_list", `{"ok":true}`, "", false, 0, true},
		{"missing_id", `[{}]`, "", false, 0, true},
		{"unsafe_id", `[{"id":"--self"}]`, "", false, 0, true},
		{"parent_as_child", `[{"id":"thr_example123"}]`, "", false, 0, true},
		{"archived", `[{"id":"thr_child"}]`, strings.Replace(childShow("active"), `"title":`, `"archivedAt":123,"title":`, 1), false, 0, false},
		{"deleted", `[{"id":"thr_child"}]`, strings.Replace(childShow("active"), `"title":`, `"deletedAt":123,"title":`, 1), false, 0, false},
		{"invalid_archive", `[{"id":"thr_child"}]`, strings.Replace(childShow("active"), `"title":`, `"archivedAt":false,"title":`, 1), false, 0, true},
		{"invalid_delete", `[{"id":"thr_child"}]`, strings.Replace(childShow("active"), `"title":`, `"deletedAt":0,"title":`, 1), false, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newFake(`{"thread":{"status":"idle"}}`, `[]`, false)
			shows := 0
			a.run = func(ctx context.Context, stdin string, args ...string) ([]byte, error) {
				if _, ok := ctx.Deadline(); !ok || stdin != "" {
					t.Fatal("unbounded or mutating child query")
				}
				if reflect.DeepEqual(args, []string{"thread", "list", "--parent-thread", "thr_example123", "--include-hidden", "--json"}) {
					return []byte(tc.list), nil
				}
				if reflect.DeepEqual(args, []string{"thread", "interactions", "list", "thr_child", "--json"}) {
					return []byte(`[]`), nil
				}
				if !reflect.DeepEqual(args, []string{"thread", "show", "thr_child", "--json"}) {
					t.Fatalf("unexpected command: %v", args)
				}
				shows++
				if tc.fail {
					return []byte(tc.show), errors.New("private fixture text")
				}
				return []byte(tc.show), nil
			}
			active, unknown, _, _, _ := a.childWork(context.Background())
			if active != tc.active || unknown != tc.unknown || shows > 1 {
				t.Fatalf("active=%d unknown=%v shows=%d", active, unknown, shows)
			}
		})
	}
}

func TestChildDiscoveryFailureAndBounds(t *testing.T) {
	for _, list := range []string{`[]`, `[` + strings.TrimSuffix(strings.Repeat(`{"id":"thr_child"},`, 201), ",") + `]`} {
		a, _ := newFake(`{}`, `[]`, false)
		a.run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if args[1] != "list" {
				t.Fatal("oversized inventory queried children")
			}
			if list == `[]` {
				return []byte(list), errors.New("unsupported command")
			}
			return []byte(list), nil
		}
		if n, u, _, e, _ := a.childWork(context.Background()); n != 0 || !u || len(e) != 0 {
			t.Fatal("incomplete inventory permitted a wake")
		}
	}
	a, _ := newFake(`{}`, `[]`, false)
	a.Timeout = time.Millisecond
	a.run = func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		<-ctx.Done()
		return []byte(`[]`), nil
	}
	if n, u, _, e, _ := a.childWork(context.Background()); n != 0 || !u || len(e) != 0 {
		t.Fatal("expired query permitted a wake")
	}
}

func TestObserveActiveChildSuppressesParentUntilFinished(t *testing.T) {
	for _, parentStatus := range []string{"idle", "active", "error"} {
		t.Run(parentStatus, func(t *testing.T) {
			a, _ := newFake(fmt.Sprintf(`{"thread":{"status":%q}}`, parentStatus), `[]`, false)
			baseRun := a.run
			childStatus := "active"
			a.run = func(ctx context.Context, stdin string, args ...string) ([]byte, error) {
				if args[1] == "list" {
					return []byte(`[{"id":"thr_child","visibility":"hidden"}]`), nil
				}
				if args[1] == "show" && args[2] == "thr_child" {
					return []byte(childShow(childStatus)), nil
				}
				return baseRun(ctx, stdin, args...)
			}
			in := decide.Input{Control: decide.Control{Enabled: true}, InWindow: true, StallAfter: time.Minute, MinWakeInterval: time.Minute, MaxNudges: 2, MaxReprompts: 2}
			for i := 0; i < 6; i++ {
				obs, err := a.Observe(context.Background())
				if err != nil || obs.ActiveChildren != 1 || obs.ChildrenUnverified || string(obs.State) != parentStatus {
					t.Fatalf("%+v %v", obs, err)
				}
				in.Obs, in.UnchangedFor, in.SinceWake = obs, time.Duration(i+1)*time.Hour, time.Duration(i+1)*time.Hour
				d := decide.Decide(in)
				if parentStatus == "error" {
					if d.Action != decide.Reprompt {
						t.Fatalf("%+v", d)
					}
					continue
				}
				if d.Action != decide.None || d.Reason != "child work running" {
					t.Fatalf("%+v", d)
				}
			}
			childStatus = "idle"
			in.Obs, _ = a.Observe(context.Background())
			want := map[string]decide.Action{"idle": decide.Wake, "active": decide.Nudge, "error": decide.Reprompt}[parentStatus]
			if d := decide.Decide(in); d.Action != want {
				t.Fatalf("child finished: %+v", d)
			}
		})
	}
}

func TestChildWorkListsErroredChildren(t *testing.T) {
	show := func(id, status, extra string) string {
		return fmt.Sprintf(`{"thread":{"id":%q,"parentThreadId":"thr_example123","status":%q,"title":"private fixture text"%s}}`, id, status, extra)
	}
	for _, tc := range []struct {
		name        string
		children    map[string]string
		pending     string
		wantActive  int
		wantErrored string
		wantUnknown bool
		wantWaiting string
	}{
		{"none", map[string]string{}, "", 0, "", false, ""},
		{"all errored, listed in order", map[string]string{"thr_c": show("thr_c", "error", ""), "thr_a": show("thr_a", "error", ""), "thr_b": show("thr_b", "error", "")}, "", 0, "thr_a,thr_b,thr_c", false, ""},
		{"errored beside active, idle and starting", map[string]string{"thr_a": show("thr_a", "error", ""), "thr_b": show("thr_b", "active", ""), "thr_c": show("thr_c", "idle", ""), "thr_d": show("thr_d", "starting", "")}, "", 1, "thr_a", false, ""},
		{"archived or deleted errored child is not counted", map[string]string{"thr_a": show("thr_a", "error", `,"archivedAt":123`), "thr_b": show("thr_b", "error", `,"deletedAt":123`)}, "", 0, "", false, ""},
		{"reparented errored child is not counted", map[string]string{"thr_a": strings.Replace(show("thr_a", "error", ""), "thr_example123", "thr_other", 1)}, "", 0, "", false, ""},
		{"errored child waiting on a person is listed in both", map[string]string{"thr_a": show("thr_a", "error", "")}, "thr_a", 0, "thr_a", false, "thr_a"},
		{"unknown status beside an errored child is unverified", map[string]string{"thr_a": show("thr_a", "error", ""), "thr_b": show("thr_b", "private fixture text", "")}, "", 0, "thr_a", true, ""},
		{"unreadable child beside an errored child is unverified", map[string]string{"thr_a": show("thr_a", "error", ""), "thr_b": `private fixture text`}, "", 0, "thr_a", true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newFake(`{"thread":{"status":"idle"}}`, `[]`, false)
			var ids []string
			for id := range tc.children {
				ids = append(ids, fmt.Sprintf(`{"id":%q}`, id), fmt.Sprintf(`{"id":%q}`, id))
			}
			a.run = func(_ context.Context, stdin string, args ...string) ([]byte, error) {
				switch {
				case stdin != "":
					t.Fatal("a child query carried input")
				case len(args) == 6 && args[1] == "list":
					return []byte("[" + strings.Join(ids, ",") + "]"), nil
				case len(args) == 4 && args[1] == "show" && tc.children[args[2]] != "":
					return []byte(tc.children[args[2]]), nil
				case len(args) == 5 && args[1] == "interactions" && args[2] == "list":
					if args[3] == tc.pending {
						return []byte(fmt.Sprintf(`[{"threadId":%q,"status":"pending","payload":{"text":"private fixture text"}}]`, args[3])), nil
					}
					return []byte(`[]`), nil
				}
				t.Fatalf("a child was asked for more than status: %v", args)
				return nil, nil
			}
			active, unknown, waiting, errored, _ := a.childWork(context.Background())
			if active != tc.wantActive || unknown != tc.wantUnknown || strings.Join(errored, ",") != tc.wantErrored || strings.Join(waiting, ",") != tc.wantWaiting {
				t.Fatalf("active=%d unknown=%t waiting=%v errored=%v", active, unknown, waiting, errored)
			}
		})
	}
}

func TestObserveErroredChildrenDoNotCountAsRunningWork(t *testing.T) {
	for _, parentStatus := range []string{"idle", "active", "error"} {
		t.Run(parentStatus, func(t *testing.T) {
			a, calls := newFake(fmt.Sprintf(`{"thread":{"status":%q}}`, parentStatus), `[]`, false)
			baseRun := a.run
			a.run = func(ctx context.Context, stdin string, args ...string) ([]byte, error) {
				if args[1] == "list" {
					return []byte(`[{"id":"thr_child"},{"id":"thr_child_two"}]`), nil
				}
				if args[1] == "show" && strings.HasPrefix(args[2], "thr_child") {
					return []byte(strings.Replace(childShow("error"), `"id":"thr_child"`, fmt.Sprintf(`"id":%q`, args[2]), 1)), nil
				}
				return baseRun(ctx, stdin, args...)
			}
			obs, err := a.Observe(context.Background())
			if err != nil || obs.ActiveChildren != 0 || obs.ChildrenUnverified || len(obs.AwaitingChildren) != 0 || strings.Join(obs.ErroredChildren, ",") != "thr_child,thr_child_two" {
				t.Fatalf("%+v %v", obs, err)
			}
			in := decide.Input{Control: decide.Control{Enabled: true}, InWindow: true, Obs: obs, StallAfter: time.Minute, MinWakeInterval: time.Minute, UnchangedFor: time.Hour, SinceWake: time.Hour, MaxNudges: 2, MaxReprompts: 2}
			want := map[string]decide.Action{"idle": decide.Wake, "active": decide.Nudge, "error": decide.Reprompt}[parentStatus]
			if d := decide.Decide(in); d.Action != want {
				t.Fatalf("%+v", d)
			}
			for _, c := range *calls {
				if len(c.args) > 2 && strings.HasPrefix(c.args[2], "thr_child") && c.args[1] != "show" {
					t.Fatalf("child command: %v", c.args)
				}
				if c.args[1] == "tell" || c.args[1] == "stop" {
					t.Fatalf("mutating command: %v", c.args)
				}
			}
		})
	}
}

func TestChildWorkListsHealthyChildren(t *testing.T) {
	show := func(id, status string) string {
		return fmt.Sprintf(`{"thread":{"id":%q,"parentThreadId":"thr_example123","status":%q}}`, id, status)
	}
	shows := map[string]string{
		"thr_a": show("thr_a", "active"), "thr_b": show("thr_b", "idle"), "thr_c": show("thr_c", "error"),
		"thr_d": show("thr_d", "starting"), "thr_e": show("thr_e", "fictional-new-status"), "thr_f": `fictional unreadable reply`,
		"thr_g": strings.Replace(show("thr_g", "idle"), "thr_example123", "thr_other", 1),
	}
	a, _ := newFake(`{"thread":{"status":"idle"}}`, `[]`, false)
	a.run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		switch args[1] {
		case "list":
			return []byte(`[{"id":"thr_a"},{"id":"thr_b"},{"id":"thr_c"},{"id":"thr_d"},{"id":"thr_e"},{"id":"thr_f"},{"id":"thr_g"}]`), nil
		case "show":
			return []byte(shows[args[2]]), nil
		}
		return []byte(`[]`), nil
	}
	_, unknown, _, errored, healthy := a.childWork(context.Background())
	if !unknown || strings.Join(errored, ",") != "thr_c" || strings.Join(healthy, ",") != "thr_a,thr_b,thr_d" {
		t.Fatalf("unknown=%t errored=%v healthy=%v", unknown, errored, healthy)
	}
	obsAdapter, _ := newFake(`{"thread":{"status":"idle"}}`, `[]`, false)
	base := obsAdapter.run
	obsAdapter.run = func(ctx context.Context, stdin string, args ...string) ([]byte, error) {
		if args[1] == "list" {
			return []byte(`[{"id":"thr_a"},{"id":"thr_c"}]`), nil
		}
		if args[1] == "show" && shows[args[2]] != "" {
			return []byte(shows[args[2]]), nil
		}
		return base(ctx, stdin, args...)
	}
	obs, err := obsAdapter.Observe(context.Background())
	if err != nil || strings.Join(obs.HealthyChildren, ",") != "thr_a" || strings.Join(obs.ErroredChildren, ",") != "thr_c" {
		t.Fatalf("%+v %v", obs, err)
	}
}

func TestIdleLaneWithBackgroundWorkWithholdsParentWake(t *testing.T) {
	row := func(activity string) string {
		return fmt.Sprintf(`[{"id":"thr_child","status":"idle","updatedAt":%d,"activity":%s}]`, now.UnixMilli(), activity)
	}
	counts := func(cmd, agent, plan, wf int) string {
		return fmt.Sprintf(`{"activeBackgroundAgentCount":%d,"activeBackgroundCommandCount":%d,"activePlanModeCount":%d,"activeWorkflowCount":%d}`, agent, cmd, plan, wf)
	}
	ended := func(ago time.Duration) string {
		start := now.Add(-ago - 10*time.Minute)
		return `[` + at(`{"type":"turn/started","data":{}}`, start) + `,` + at(`{"type":"turn/completed","data":{"status":"completed"}}`, now.Add(-ago)) + `]`
	}
	recent := ended(5 * time.Minute)
	pending := `[{"threadId":"thr_child","status":"pending"}]`
	for _, tc := range []struct {
		name, status, list, laneLog, interactions string
		want                                      decide.Action
		reason                                    string
	}{
		{"background command", "idle", row(counts(1, 0, 0, 0)), recent, `[]`, decide.None, "child work running"},
		{"background agent", "idle", row(counts(0, 1, 0, 0)), recent, `[]`, decide.None, "child work running"},
		{"workflow", "idle", row(counts(0, 0, 0, 1)), recent, `[]`, decide.None, "child work running"},
		{"just inside the window", "idle", row(counts(1, 0, 0, 0)), ended(BackgroundWorkWindow - time.Second), `[]`, decide.None, "child work running"},
		{"finished lane", "idle", row(counts(0, 0, 0, 0)), recent, `[]`, decide.Wake, decide.IdleWakeReason},
		{"window passed", "idle", row(counts(1, 0, 0, 0)), ended(BackgroundWorkWindow), `[]`, decide.Wake, decide.IdleWakeReason},
		{"plan mode only", "idle", row(counts(0, 0, 1, 0)), recent, `[]`, decide.Wake, decide.IdleWakeReason},
		{"no activity", "idle", fmt.Sprintf(`[{"id":"thr_child","updatedAt":%d}]`, now.UnixMilli()), recent, `[]`, decide.Wake, decide.IdleWakeReason},
		{"malformed activity", "idle", row(`{"activeBackgroundCommandCount":"1"}`), recent, `[]`, decide.None, "child status unverified"},
		{"negative count", "idle", row(counts(-1, 0, 0, 0)), recent, `[]`, decide.None, "child status unverified"},
		{"no turn end on record", "idle", row(counts(1, 0, 0, 0)), `[` + at(`{"type":"turn/started","data":{}}`, now.Add(-time.Minute)) + `]`, `[]`, decide.Wake, decide.IdleWakeReason},
		{"lane log unreadable", "idle", row(counts(1, 0, 0, 0)), `private fixture text`, `[]`, decide.Wake, decide.IdleWakeReason},
		{"turn end ahead of the clock", "idle", row(counts(1, 0, 0, 0)), ended(-time.Minute), `[]`, decide.Wake, decide.IdleWakeReason},
		{"lane in error", "error", strings.Replace(row(counts(1, 0, 0, 0)), "idle", "error", 1), recent, `[]`, decide.Wake, decide.IdleWakeReason},
		{"lane waiting on a person", "idle", row(counts(1, 0, 0, 0)), recent, pending, decide.AwaitUser, "children waiting on a person (pending interaction): thr_child"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newFakeWithInteractions(`{"thread":{"status":"idle"}}`, `[]`, tc.interactions, false)
			base := a.run
			a.run = func(ctx context.Context, stdin string, args ...string) ([]byte, error) {
				switch {
				case args[1] == "list":
					return []byte(tc.list), nil
				case args[1] == "show" && args[2] == "thr_child":
					return []byte(childShow(tc.status)), nil
				case args[1] == "log" && args[2] == "thr_child":
					return pageLog(tc.laneLog, args), nil
				}
				return base(ctx, stdin, args...)
			}
			obs, err := a.Observe(context.Background())
			if err != nil || obs.ChildrenUnverified != (tc.want == decide.AwaitUser || tc.reason == "child status unverified") {
				t.Fatalf("%+v %v", obs, err)
			}
			working := tc.reason == "child work running"
			if (obs.ActiveChildren == 1) != working || (len(obs.ActiveChildIDs) == 1) != working {
				t.Fatalf("active lanes %d %v", obs.ActiveChildren, obs.ActiveChildIDs)
			}
			if tc.status == "error" && (len(obs.ErroredChildren) != 1 || obs.ActiveChildren != 0) {
				t.Fatalf("a lane in error with background work: %+v", obs)
			}
			in := decide.Input{Obs: obs, Control: decide.Control{Enabled: true}, InWindow: true, StallAfter: time.Minute, MinWakeInterval: time.Minute, MaxNudges: 2, MaxReprompts: 2, SinceWake: time.Hour, UnchangedFor: time.Hour}
			if d := decide.Decide(in); d.Action != tc.want || d.Reason != tc.reason {
				t.Fatalf("%+v", d)
			}
		})
	}
}

func TestShortChildEvidence(t *testing.T) {
	const id = `{"id":"thr_child"}`
	const other = `{"id":"thr_other"}`
	const show = `{"thread":{"id":"thr_child","parentThreadId":"thr_example123","status":"idle"}}`
	for _, tc := range []struct {
		name, row, reply string
		shows, queries   int
	}{
		{"scalar", `true`, "", 0, 0},
		{"wrong ID type", `{"id":42}`, "", 0, 0},
		{"duplicate ID", `{"id":"thr_bad","id":"thr_child"}`, "", 0, 0},
		{"aliased ID", `{"ID":"thr_child"}`, "", 0, 0},
		{"conflicting rows", id + `,{"id":"thr_child","hasPendingInteraction":true}`, show, 1, 1},
		{"wrong parent", `{"id":"thr_child","parentThreadId":"thr_other"}`, show, 1, 1},
		{"archived", `{"id":"thr_child","archivedAt":123}`, show, 1, 1},
		{"deleted", `{"id":"thr_child","deletedAt":false}`, show, 1, 1},
		{"status changed", `{"id":"thr_child","status":"active"}`, show, 1, 1},
		{"null status", `{"id":"thr_child","status":null}`, show, 1, 1},
		{"aliased status", `{"id":"thr_child","\u017ftatus":"idle"}`, show, 1, 1},
		{"duplicate flag", `{"id":"thr_child","hasPendingInteraction":true,"hasPendingInteractio\u006e":false}`, show, 1, 1},
		{"null flag", `{"id":"thr_child","hasPendingInteraction":null}`, show, 1, 1},
		{"null activity", `{"id":"thr_child","activity":null}`, show, 1, 1},
		{"duplicate counts", `{"id":"thr_child","activity":{"activeWorkflowCount":1,"activeWorkflowCount":0}}`, show, 1, 1},
		{"aliased count", `{"id":"thr_child","activity":{"ActiveBackgroundAgentCount":0}}`, show, 1, 1},
		{"fractional count", `{"id":"thr_child","activity":{"activeWorkflowCount":0.5}}`, show, 1, 1},
		{"overflow", `{"id":"thr_child","activity":{"activeBackgroundCommandCount":9223372036854775808}}`, show, 1, 1},
		{"flag on missing lane", `{"id":"thr_child","hasPendingInteraction":true}`, `{"ok":false,"error":{"code":"thread_not_found"}}`, 1, 0},
		{"ambiguous gone", id, `{"ok":false,"error":{"code":"unavailable","Code":"thread_not_found"}}`, 1, 0},
		{"duplicate envelope", id, `{"thread":{},` + show[1:], 1, 0},
		{"null success", id, `{"ok":null,` + show[1:], 1, 0},
		{"ambiguous archive", id, strings.Replace(show, `"status"`, `"archivedAt":null,"archivedAt":123,"status"`, 1), 1, 0},
		{"aliased parent", id, strings.Replace(show, "parentThreadId", "ParentThreadId", 1), 1, 0},
		{"malformed status", id, strings.Replace(show, `"idle"`, "true", 1), 1, 1},
		{"duplicate status", id, strings.Replace(show, `"idle"`, `"error","status":"idle"`, 1), 1, 1},
		{"invalid agents", id, strings.Replace(show, `"idle"`, `"idle","activeBackgroundAgentCount":null`, 1), 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, pending := range []bool{false, true} {
				a, _ := newFake("{}", "[]", false)
				lists, shows, queries := 0, 0, 0
				a.run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
					switch args[1] {
					case "list":
						lists++
						return []byte("[" + tc.row + "," + other + "]"), nil
					case "show":
						shows++
						if args[2] == "thr_other" {
							return []byte(strings.Replace(show, "thr_child", "thr_other", 1)), nil
						}
						if args[2] == "thr_child" {
							return []byte(tc.reply), nil
						}
					case "interactions":
						queries++
						if pending {
							return fmt.Appendf(nil, `[{"threadId":%q,"status":"pending"}]`, args[3]), nil
						}
						return []byte("[]"), nil
					}
					t.Fatalf("unexpected read %v", args)
					return nil, nil
				}
				_, unknown, waiting, _, _ := a.childWork(context.Background())
				want := ""
				if pending {
					want = "thr_other"
					if tc.queries == 1 {
						want = "thr_child,thr_other"
					}
				}
				if !unknown || a.directChildren.Complete || strings.Join(waiting, ",") != want || lists != 1 || shows != tc.shows+1 || queries != tc.queries+1 {
					t.Fatalf("pending=%t unknown=%t complete=%t waiting=%v reads=%d/%d/%d", pending, unknown, a.directChildren.Complete, waiting, lists, shows, queries)
				}
			}
		})
	}
}
