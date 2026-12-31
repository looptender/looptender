package bb

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
)

func fakeLanes(t *testing.T, answers map[string]string) (*Adapter, *[]string) {
	t.Helper()
	a := New(config.BB{Thread: "thr_example123"})
	var calls []string
	a.run = func(_ context.Context, stdin string, args ...string) ([]byte, error) {
		line := strings.Join(args, " ")
		calls = append(calls, line)
		if stdin != "" {
			t.Errorf("%s was given stdin", line)
		}
		out, ok := answers[line]
		if !ok {
			return nil, errors.New("exit status 1")
		}
		if strings.Contains(out, `"ok":false`) {
			return []byte(out), errors.New("exit status 1")
		}
		return []byte(out), nil
	}
	return a, &calls
}

func show(id, parent, status string, extra string) string {
	return fmt.Sprintf(`{"thread":{"id":%q,"parentThreadId":%q,"status":%q,"title":"PRIVATE_TITLE"%s}}`, id, parent, status, extra)
}

func TestLaneChildrenVerifiesEachChild(t *testing.T) {
	list := `[{"id":"thr_lane_a"},{"id":"thr_lane_b"},{"id":"thr_lane_c"},{"id":"thr_lane_d"},{"id":"thr_lane_e"},{"id":"thr_lane_a"},{"id":"thr_example123"},{"id":"not a thread"}]`
	a, calls := fakeLanes(t, map[string]string{
		"thread list --parent-thread thr_example123 --include-hidden --json": list,
		"thread show thr_lane_a --json":                                      show("thr_lane_a", "thr_example123", "active", ""),
		"thread show thr_lane_b --json":                                      show("thr_lane_b", "thr_other", "active", ""),
		"thread show thr_lane_c --json":                                      show("thr_lane_c", "thr_example123", "error", `,"queuedMessageCount":1`),
		"thread show thr_lane_d --json":                                      show("thr_lane_d", "thr_example123", "active", `,"archivedAt":1700000000000`),
		"thread show thr_lane_e --json":                                      `{"ok":false,"error":{"code":"thread_not_found"}}`,
	})
	kids, notChecked, err := a.LaneChildren(context.Background(), "thr_example123", 50)
	if err != nil || notChecked != 0 {
		t.Fatalf("%v %d", err, notChecked)
	}
	got := []string{}
	for _, k := range kids {
		got = append(got, fmt.Sprintf("%s:%v:%s:%d", k.ID, k.Verified, k.Status, k.Queued))
	}
	want := "thr_lane_a:true:active:0 thr_lane_c:true:error:1 not a thread:false::0"
	if strings.Join(got, " ") != want {
		t.Fatalf("%s", strings.Join(got, " "))
	}
	for _, c := range *calls {
		if !strings.HasPrefix(c, "thread list ") && !strings.HasPrefix(c, "thread show ") {
			t.Fatalf("ran %q", c)
		}
	}
	a, calls = fakeLanes(t, map[string]string{
		"thread list --parent-thread thr_example123 --include-hidden --json": list,
		"thread show thr_lane_a --json":                                      show("thr_lane_a", "thr_example123", "active", ""),
		"thread show thr_lane_b --json":                                      show("thr_lane_b", "thr_example123", "idle", ""),
	})
	kids, notChecked, err = a.LaneChildren(context.Background(), "thr_example123", 2)
	if err != nil || len(kids) != 2 || notChecked != 4 || len(*calls) != 3 {
		t.Fatalf("%v %d %d %v", err, len(kids), notChecked, *calls)
	}
	for _, out := range []string{"", `{"ok":false,"error":{"code":"thread_host_offline"}}`, `null`, `{"not":"an array"}`} {
		answers := map[string]string{}
		if out != "" {
			answers["thread list --parent-thread thr_example123 --include-hidden --json"] = out
		}
		a, _ := fakeLanes(t, answers)
		_, _, err := a.LaneChildren(context.Background(), "thr_example123", 50)
		var le *adapter.LaneStopError
		if !errors.As(err, &le) || le.Class == "" {
			t.Errorf("%q: %v", out, err)
		}
	}
	if _, _, err := a.LaneChildren(context.Background(), "thr_x --json; rm", 50); err == nil {
		t.Fatal("listed a parent that is not a thread ID")
	}
}

func TestStopLane(t *testing.T) {
	a, calls := fakeLanes(t, map[string]string{
		"thread stop thr_lane_a --json": `{"ok":true}`,
		"thread stop thr_lane_b --json": `{"ok":false,"error":{"code":"thread_host_offline","message":"PRIVATE"}}`,
	})
	ctx := context.Background()
	if err := a.StopLane(ctx, "thr_lane_a"); err != nil {
		t.Fatal(err)
	}
	var le *adapter.LaneStopError
	if err := a.StopLane(ctx, "thr_lane_b"); !errors.As(err, &le) || le.Class != "thread_host_offline" || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("%v", err)
	}
	if err := a.StopLane(ctx, "thr_lane_z"); !errors.As(err, &le) || le.Class != "failed" {
		t.Fatalf("%v", err)
	}
	before := len(*calls)
	for _, id := range []string{"thr_example123", "", "thr_x --json; rm"} {
		if a.StopLane(ctx, id) == nil {
			t.Errorf("stopped %q", id)
		}
		if _, err := a.CancelLaneRetry(ctx, id); err == nil {
			t.Errorf("cancelled %q", id)
		}
	}
	if len(*calls) != before {
		t.Fatalf("ran %v", (*calls)[before:])
	}
	for _, c := range *calls {
		if !strings.HasPrefix(c, "thread stop ") {
			t.Fatalf("ran %q", c)
		}
	}
}

func TestGoneLanesUseNoneOfTheBound(t *testing.T) {
	answers := map[string]string{}
	var list []string
	for i := 0; i < 60; i++ {
		id := fmt.Sprintf("thr_done_%02d", i)
		list = append(list, fmt.Sprintf(`{"id":%q}`, id))
		switch i % 3 {
		case 0:
			answers["thread show "+id+" --json"] = show(id, "thr_example123", "idle", `,"archivedAt":1700000000000`)
		case 1:
			answers["thread show "+id+" --json"] = show(id, "thr_example123", "idle", `,"deletedAt":1700000000000`)
		default:
			answers["thread show "+id+" --json"] = `{"ok":false,"error":{"code":"thread_not_found"}}`
		}
	}
	list = append(list, `{"id":"thr_lane_live"}`)
	answers["thread list --parent-thread thr_example123 --include-hidden --json"] = "[" + strings.Join(list, ",") + "]"
	answers["thread show thr_lane_live --json"] = show("thr_lane_live", "thr_example123", "active", "")
	a, _ := fakeLanes(t, answers)
	kids, notChecked, err := a.LaneChildren(context.Background(), "thr_example123", 50)
	if err != nil || notChecked != 0 || len(kids) != 1 || kids[0].ID != "thr_lane_live" || !kids[0].Verified {
		t.Fatalf("%v %d %+v", err, notChecked, kids)
	}
}

func TestDeleteLaneQueueReadsOnlyIDs(t *testing.T) {
	a, calls := fakeLanes(t, map[string]string{
		"thread queue list thr_lane_p --json":               `[{"id":"qm_example1","threadId":"thr_lane_p","text":"PRIVATE"},{"id":"qm_example2","threadId":"thr_lane_p","input":[{"text":"PRIVATE"}]}]`,
		"thread queue delete thr_lane_p qm_example1 --json": `{"ok":true}`,
		"thread queue delete thr_lane_p qm_example2 --json": `{"ok":false,"error":{"code":"queued_message_not_found"}}`,
		"thread queue list thr_lane_q --json":               `[]`,
		"thread queue list thr_lane_x --json":               `[{"id":"qm_example3","threadId":"thr_other"}]`,
		"thread queue list thr_lane_y --json":               `[{"id":"qm_example4","threadId":"thr_lane_y"}]`,
		"thread queue delete thr_lane_y qm_example4 --json": `{"ok":false,"error":{"code":"thread_host_offline","message":"PRIVATE"}}`,
	})
	ctx := context.Background()
	if n, err := a.DeleteLaneQueue(ctx, "thr_lane_p"); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	if n, err := a.DeleteLaneQueue(ctx, "thr_lane_q"); n != 0 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	var le *adapter.LaneStopError
	if _, err := a.DeleteLaneQueue(ctx, "thr_lane_x"); !errors.As(err, &le) || le.Class != "queue_unreadable" {
		t.Fatalf("another thread's row: %v", err)
	}
	if _, err := a.DeleteLaneQueue(ctx, "thr_lane_y"); !errors.As(err, &le) || le.Class != "thread_host_offline" || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("%v", err)
	}
	for _, c := range *calls {
		if strings.Contains(c, "qm_example3") && strings.HasPrefix(c, "thread queue delete") {
			t.Fatal("deleted another thread's row")
		}
	}
	before := len(*calls)
	if _, err := a.DeleteLaneQueue(ctx, "thr_example123"); err == nil || len(*calls) != before {
		t.Fatal("the supervised thread's queue was touched")
	}
}

func manyLanes(n int, last string) (rows []string, answers map[string]string) {
	answers = map[string]string{}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("thr_rest_%04d", i)
		rows = append(rows, fmt.Sprintf(`{"id":%q,"status":"idle","queuedWork":"none"}`, id))
		answers["thread show "+id+" --json"] = show(id, "thr_example123", "idle", "")
	}
	rows = append(rows, last)
	return rows, answers
}

func TestAnOldWorkingLanePastTheFirstPageIsStoppable(t *testing.T) {
	const first = "thread list --parent-thread thr_example123 --include-hidden --json"
	const full = "thread list --parent-thread thr_example123 --include-hidden --limit 5000 --json"
	rows, answers := manyLanes(200, `{"id":"thr_lane_old","status":"active","queuedWork":"none"}`)
	answers["thread show thr_lane_old --json"] = show("thr_lane_old", "thr_example123", "active", "")
	answers[first] = "[" + strings.Join(rows[:200], ",") + "]"
	answers[full] = "[" + strings.Join(rows, ",") + "]"
	a, _ := fakeLanes(t, answers)
	kids, notChecked, err := a.LaneChildren(context.Background(), "thr_example123", 50)
	if err != nil || len(kids) != 50 || notChecked != 151 {
		t.Fatalf("%v %d %d", err, len(kids), notChecked)
	}
	if kids[0].ID != "thr_lane_old" || !kids[0].Verified || kids[0].Status != "active" {
		t.Fatalf("first %+v", kids[0])
	}

	delete(answers, full)
	a, _ = fakeLanes(t, answers)
	kids, _, err = a.LaneChildren(context.Background(), "thr_example123", 50)
	var le *adapter.LaneStopError
	if !errors.As(err, &le) || len(kids) != 50 {
		t.Fatalf("the first page was lost or passed for the whole list: %v %d", err, len(kids))
	}
}

func TestALongerListingThatHangsLeavesTimeForTheFirstPage(t *testing.T) {
	const first = "thread list --parent-thread thr_example123 --include-hidden --json"
	rows, answers := manyLanes(199, `{"id":"thr_lane_new","status":"active","queuedWork":"none"}`)
	answers["thread show thr_lane_new --json"] = show("thr_lane_new", "thr_example123", "active", "")
	answers[first] = "[" + strings.Join(rows, ",") + "]"
	a, _ := fakeLanes(t, answers)
	run := a.run
	a.run = func(ctx context.Context, stdin string, args ...string) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), "--limit") {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return run(ctx, stdin, args...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	kids, notChecked, err := a.LaneChildren(ctx, "thr_example123", 50)
	var le *adapter.LaneStopError
	if !errors.As(err, &le) || le.Class != "timeout" || len(kids) != 50 || notChecked != 150 || !kids[0].Verified || kids[0].ID != "thr_lane_new" {
		t.Fatalf("%v %d kids, %d not checked", err, len(kids), notChecked)
	}
}

func TestAListingAtItsMostIsReportedAsPartial(t *testing.T) {
	const first = "thread list --parent-thread thr_example123 --include-hidden --json"
	const full = "thread list --parent-thread thr_example123 --include-hidden --limit 5000 --json"
	for n, partial := range map[int]bool{laneListMax - 1: false, laneListMax: true} {
		rows, answers := manyLanes(n-1, `{"id":"thr_lane_old","status":"active","queuedWork":"none"}`)
		answers["thread show thr_lane_old --json"] = show("thr_lane_old", "thr_example123", "active", "")
		answers[first] = "[" + strings.Join(rows[:200], ",") + "]"
		answers[full] = "[" + strings.Join(rows, ",") + "]"
		a, _ := fakeLanes(t, answers)
		kids, notChecked, err := a.LaneChildren(context.Background(), "thr_example123", 50)
		if (err != nil) != partial || len(kids) != 50 || kids[0].ID != "thr_lane_old" || notChecked != n-50 {
			t.Errorf("%d rows: %v %d kids, %d not checked", n, err, len(kids), notChecked)
		}
	}
}

func TestLanesThatMayRunComeFirst(t *testing.T) {
	rows := []string{
		`{"id":"thr_a","status":"idle","queuedWork":"none"}`,
		`{"id":"thr_b","status":"error","queuedWork":"none"}`,
		`{"id":"thr_c","status":"idle","queuedWork":"waiting"}`,
		`{"id":"thr_d","status":"pending","queuedWork":"waiting"}`,
		`{"id":"thr_e","status":"error","queuedWork":"waiting"}`,
		`{"id":"thr_f","status":"error"}`,
		`{"id":"thr_g","status":"starting","queuedWork":"none"}`,
		`{"id":"thr_h"}`,
		`{"id":"thr_i","status":"made_up"}`,
		`{"id":"thr_j","status":"active"}`,
	}
	answers := map[string]string{"thread list --parent-thread thr_example123 --include-hidden --json": "[" + strings.Join(rows, ",") + "]"}
	for _, c := range "abcdefghij" {
		id := "thr_" + string(c)
		answers["thread show "+id+" --json"] = show(id, "thr_example123", "idle", "")
	}
	a, _ := fakeLanes(t, answers)
	kids, _, err := a.LaneChildren(context.Background(), "thr_example123", 50)
	got := ""
	for _, k := range kids {
		got += strings.TrimPrefix(k.ID, "thr_")
	}
	if err != nil || got != "efghijcdab" {
		t.Fatalf("%v %s", err, got)
	}
}
