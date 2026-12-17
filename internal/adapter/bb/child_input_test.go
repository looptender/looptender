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

func TestChildPendingStructuredStatuses(t *testing.T) {
	const pending = `{"threadId":"thr_child","status":"pending"}`
	const malformed = `{"threadId":"thr_child","status":true}`
	for _, tc := range []struct {
		name, body             string
		fail, pending, unknown bool
	}{
		{"permission", `[{"threadId":"thr_child","status":"pending","payload":{"type":"approval","command":"fictional private command"}}]`, false, true, false},
		{"question", `[{"threadId":"thr_child","status":"pending","payload":{"type":"question","text":"fictional private question"}}]`, false, true, false},
		{"empty", `[]`, false, false, false},
		{"resolved", `[{"threadId":"thr_child","status":"resolved"}]`, false, false, false},
		{"interrupted", `[{"threadId":"thr_child","status":"interrupted"}]`, false, false, false},
		{"resolving", `[{"threadId":"thr_child","status":"resolving"}]`, false, false, true},
		{"other_thread", `[{"threadId":"thr_other","status":"pending"}]`, false, false, true},
		{"missing_identity", `[{"status":"pending"}]`, false, false, true},
		{"missing_status", `[{"threadId":"thr_child"}]`, false, false, true},
		{"unknown_status", `[{"threadId":"thr_child","status":"private fixture text"}]`, false, false, true},
		{"null", `null`, false, false, true},
		{"envelope", `{"ok":true}`, false, false, true},
		{"bad_json", `private fixture text`, false, false, true},
		{"command_failed", `[{"threadId":"thr_child","status":"pending"}]`, true, false, true},
		{"partial_known", `[{"threadId":"thr_child","status":"pending"},{"threadId":"thr_child"}]`, false, true, true},
		{"malformed_first", "[" + malformed + "," + pending + "]", false, true, true},
		{"malformed_last", "[" + pending + "," + malformed + "]", false, true, true},
		{"non_object", "[false," + pending + "]", false, true, true},
		{"wrong_thread_and_malformed", `[{"threadId":"thr_other","status":"pending"},` + malformed + "]", false, false, true},
		{"bad_identity", `[{"threadId":true,"status":"pending"}]`, false, false, true},
		{"ambiguous_identity", `[{"threadId":"thr_other","threadId":"thr_child","status":"pending"}]`, false, false, true},
		{"ambiguous_status", `[{"threadId":"thr_child","status":"resolved","status":"pending"}]`, false, false, true},
		{"escaped_repetition", `[{"threadId":"thr_child","status":"pending","statu\u0073":"pending"}]`, false, false, true},
		{"identity_alias", `[{"THREADID":"thr_child","status":"pending"}]`, false, false, true},
		{"identity_alias_before_exact", `[{"ThreadId":"thr_child","threadId":"thr_child","status":"pending"}]`, false, false, true},
		{"status_alias", `[{"threadId":"thr_child","STATUS":"interrupted"}]`, false, false, true},
		{"escaped_exact_keys", `[{"statu\u0073":"pending","thread\u0049d":"thr_child"}]`, false, true, false},
		{"unknown_metadata", `[{"threadId":"thr_child","extra":{"STATUS":"pending"},"extra":1e999,"status":"resolved"}]`, false, false, false},
		{"truncated", "[" + pending + ",", false, false, true},
		{"trailing", "[" + pending + "][]", false, false, true},
		{"at_limit", "[" + strings.Repeat(malformed+",", 499) + pending + "]", false, true, true},
		{"oversized", `[` + strings.TrimSuffix(strings.Repeat(`{"threadId":"thr_child","status":"pending"},`, 501), ",") + `]`, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newFake(`{}`, `[]`, false)
			a.run = func(_ context.Context, stdin string, args ...string) ([]byte, error) {
				if stdin != "" || !reflect.DeepEqual(args, []string{"thread", "interactions", "list", "thr_child", "--json"}) {
					t.Fatal("unexpected query")
				}
				if tc.fail {
					return []byte(tc.body), errors.New("private fixture text")
				}
				return []byte(tc.body), nil
			}
			p, u := a.childPending(context.Background(), "thr_child")
			if p != tc.pending || u != tc.unknown {
				t.Fatalf("pending=%v unknown=%v", p, u)
			}
		})
	}
}

func TestInspectLaneRequiresExactTerminalStatusForRetry(t *testing.T) {
	for _, tc := range []struct {
		key  string
		want decide.LaneVerdict
	}{
		{`\u017ftatus`, decide.LaneWaitingPerson},
		{"STATUS", decide.LaneWaitingPerson},
		{`statu\u0073`, decide.LaneRetry},
	} {
		t.Run(tc.key, func(t *testing.T) {
			a, w := newLane(t)
			w.interactions = fmt.Sprintf(`[{"threadId":%q,"%s":"resolved","metadata":{"status":"pending"}}]`, laneID, tc.key)
			f := a.InspectLane(context.Background(), laneID)
			if f.WaitingOnPerson || f.InputKnown != (tc.want == decide.LaneRetry) || decide.LaneVerdictFor(f) != tc.want {
				t.Fatalf("unexpected recovery facts: %+v", f)
			}
		})
	}
}

func TestInspectLaneKeepsPendingWithIncompleteEvidence(t *testing.T) {
	a, w := newLane(t)
	w.interactions = fmt.Sprintf(`[{"status":true},{"threadId":%q,"status":"pending"}]`, laneID)
	f := a.InspectLane(context.Background(), laneID)
	if !f.WaitingOnPerson || f.InputKnown || f.ClassKnown || decide.LaneVerdictFor(f) != decide.LaneWaitingPerson {
		t.Fatalf("unexpected recovery facts: %+v", f)
	}
}

func TestChildInputRequiresCurrentRelationshipAndDeduplicates(t *testing.T) {
	for _, which := range []string{"verified", "reparented", "archived", "deleted", "gone", "wrong_id", "unknown_sibling"} {
		t.Run(which, func(t *testing.T) {
			a, _ := newFake(`{"thread":{"status":"idle"}}`, `[]`, false)
			base := a.run
			queries := 0
			a.run = func(ctx context.Context, stdin string, args ...string) ([]byte, error) {
				if args[1] == "list" {
					return []byte(`[{"id":"thr_child"},{"id":"thr_child"},{"id":"thr_other"}]`), nil
				}
				if args[1] == "show" && args[2] != "thr_example123" {
					if args[2] == "thr_other" {
						if which == "unknown_sibling" {
							return []byte(`{}`), errors.New("unavailable")
						}
						return []byte(`{"thread":{"id":"thr_other","parentThreadId":"thr_example123","status":"active"}}`), nil
					}
					s := childShow("active")
					switch which {
					case "reparented":
						s = strings.Replace(s, "thr_example123", "thr_elsewhere", 1)
					case "archived":
						s = strings.Replace(s, `"title":`, `"archivedAt":123,"title":`, 1)
					case "deleted":
						s = strings.Replace(s, `"title":`, `"deletedAt":123,"title":`, 1)
					case "gone":
						return []byte(`{"ok":false,"error":{"code":"thread_not_found"}}`), errors.New("gone")
					case "wrong_id":
						s = strings.Replace(s, "thr_child", "thr_wrong", 1)
					}
					return []byte(s), nil
				}
				if args[1] == "interactions" && args[3] != "thr_example123" {
					if args[3] == "thr_child" {
						queries++
						return []byte(`[{"threadId":"thr_child","status":"pending","text":"private fixture text"}]`), nil
					}
					return []byte(`[]`), nil
				}
				return base(ctx, stdin, args...)
			}
			obs, err := a.Observe(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			want := which == "verified" || which == "unknown_sibling"
			if want {
				if !reflect.DeepEqual(obs.AwaitingChildren, []string{"thr_child"}) || queries != 1 {
					t.Fatalf("%+v queries=%d", obs, queries)
				}
			} else if len(obs.AwaitingChildren) != 0 || queries != 0 {
				t.Fatalf("unverified child accepted: %+v", obs)
			}
		})
	}
}

func TestChildInputSharesDiscoveryDeadline(t *testing.T) {
	a, _ := newFake(`{}`, `[]`, false)
	a.run = func(ctx context.Context, _ string, args ...string) ([]byte, error) {
		if args[1] == "list" {
			return []byte(`[{"id":"thr_child"}]`), nil
		}
		if args[1] == "show" {
			return []byte(childShow("idle")), nil
		}
		<-ctx.Done()
		return []byte(fmt.Sprintf(`[{"threadId":%q,"status":"pending"}]`, args[3])), nil
	}
	a.Timeout = time.Millisecond
	if _, u, p, _, _ := a.childWork(context.Background()); !u || len(p) > 0 {
		t.Fatal("cancelled discovery accepted input")
	}
}

func TestChildInputConfirmedBeforeCancellationSurvives(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, _ := newFake(`{}`, `[]`, false)
	a.run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		switch args[1] {
		case "list":
			return []byte(`[{"id":"thr_child"},{"id":"thr_other"}]`), nil
		case "show":
			return fmt.Appendf(nil, `{"thread":{"id":%q,"parentThreadId":"thr_example123","status":"idle"}}`, args[2]), nil
		case "interactions":
			if args[3] == "thr_other" {
				cancel()
			}
			return fmt.Appendf(nil, `[{"threadId":%q,"status":"pending"}]`, args[3]), nil
		}
		t.Fatalf("unexpected query %v", args)
		return nil, nil
	}
	direct := a.AssignmentChildren(ctx)
	if ctx.Err() == nil || direct.Complete || !direct.States["thr_child"].PendingInteraction || direct.States["thr_other"].PendingInteraction {
		t.Fatalf("unexpected interaction evidence: %+v", direct)
	}
}

func TestChildInputEscalationDoesNotNeedParentLog(t *testing.T) {
	a, _ := newFake(`{}`, `[]`, false)
	a.run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		switch {
		case args[1] == "show" && args[2] == "thr_example123":
			return []byte(`{"thread":{"status":"error"}}`), nil
		case args[1] == "list":
			return []byte(`[{"id":"thr_child"}]`), nil
		case args[1] == "show" && args[2] == "thr_child":
			return []byte(childShow("idle")), nil
		case args[1] == "interactions" && args[3] == "thr_child":
			return []byte(`[{"threadId":"thr_child","status":"pending"}]`), nil
		default:
			t.Fatalf("unnecessary parent query or mutation: %v", args)
			return nil, nil
		}
	}
	obs, err := a.Observe(context.Background())
	if err != nil || obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown || len(obs.AwaitingChildren) != 1 {
		t.Fatalf("%+v %v", obs, err)
	}
}
