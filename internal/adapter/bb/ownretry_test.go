package bb

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

const (
	ownRow       = `{"id":"qm_example1","threadId":"thr_lane_a","state":"scheduled","sendAt":1795000000000,"waitingOn":{"kind":"time"},"content":"PRIVATE","payload":{"kind":"retry","retryOfTurnRequestId":"creq_first","attempt":2,"reason":"Rate limited"}}`
	personRow    = `{"id":"qm_example2","threadId":"thr_lane_a","state":"queued","sendAt":null,"waitingOn":null,"content":"PRIVATE","payload":{"kind":"inline"}}`
	overtakenRow = `{"id":"qm_example3","threadId":"thr_lane_a","state":"waiting","sendAt":null,"waitingOn":{"kind":"superseded"},"payload":{"kind":"retry","retryOfTurnRequestId":"creq_first","attempt":2,"reason":"Rate limited"}}`
	accepted     = `,"failedTurn":{"turnRequestId":"creq_example1","inputAccepted":true,"retryQueued":true}`
	neverTaken   = `,"failedTurn":{"turnRequestId":"creq_example1","inputAccepted":false,"retryQueued":true}`
	decided      = `{"threadId":"thr_lane_a","diagnostic":{"requestId":"creq_example1","observedAt":1794990000000,"decision":{"kind":"retry","reason":"Rate limited","sendAt":1795000000000}}}`
)

func retryAnswers(rows, failed, explain string) map[string]string {
	return map[string]string{
		"thread queue list thr_lane_a --json":               rows,
		"thread show thr_lane_a --json":                     show("thr_lane_a", "thr_example123", "error", failed),
		"provider-retry explain thr_lane_a --json":          explain,
		"thread queue delete thr_lane_a qm_example1 --json": `{"ok":true}`,
	}
}

func TestOnlyBBsOwnRetryIsCancelledInALane(t *testing.T) {
	personal := strings.Replace(ownRow, "Rate limited", "fictional reason", 1)
	moved := strings.Replace(ownRow, "1795000000000", "1795003600000", 1)
	for name, c := range map[string]struct {
		rows, failed, explain string
		want                  decide.RetryOwner
		fails                 bool
	}{
		"BB's own retry":               {"[" + ownRow + "]", accepted, decided, decide.RetryOwn, false},
		"beside a person's message":    {"[" + personRow + "," + ownRow + "]", accepted, decided, decide.RetryOwn, false},
		"nothing queued":               {"[]", accepted, decided, decide.RetryAbsent, false},
		"never accepted":               {"[" + ownRow + "]", neverTaken, decided, decide.RetryUndelivered, false},
		"superseded":                   {"[" + overtakenRow + "]", accepted, decided, decide.RetryUndelivered, false},
		"scheduled by a person":        {"[" + personal + "]", accepted, decided, decide.RetryUnproven, false},
		"moved by a person":            {"[" + moved + "]", accepted, decided, decide.RetryUnproven, false},
		"no failed turn reported":      {"[" + ownRow + "]", "", decided, decide.RetryUnproven, false},
		"acceptance missing":           {"[" + ownRow + "]", `,"failedTurn":{"turnRequestId":"creq_example1"}`, decided, decide.RetryUnproven, false},
		"no decision recorded":         {"[" + ownRow + "]", accepted, `{"threadId":"thr_lane_a","diagnostic":null}`, decide.RetryUnproven, false},
		"the plugin does not answer":   {"[" + ownRow + "]", accepted, "", decide.RetryUnproven, false},
		"an older row without payload": {`[{"id":"qm_example1","threadId":"thr_lane_a"}]`, accepted, decided, decide.RetryUnproven, false},
		"another thread's row":         {`[{"id":"qm_example1","threadId":"thr_other"}]`, accepted, decided, decide.RetryUnproven, true},
		"unreadable":                   {`{"not":"rows"}`, accepted, decided, decide.RetryUnproven, true},
		"no queue command":             {`{"ok":false,"error":{"code":"unknown_command"}}`, accepted, decided, decide.RetryUnproven, true},
	} {
		answers := retryAnswers(c.rows, c.failed, c.explain)
		if c.explain == "" {
			delete(answers, "provider-retry explain thr_lane_a --json")
		}
		a, calls := fakeLanes(t, answers)
		got, err := a.CancelLaneRetry(context.Background(), "thr_lane_a")
		if got != c.want || (err != nil) != c.fails || errors.As(err, new(adapter.ErrUnsupported)) != (name == "no queue command") {
			t.Errorf("%s: %s %v", name, got, err)
		}
		all := strings.Join(*calls, "\n")
		if deleted := strings.Count(all, "queue delete"); deleted > 1 || (deleted == 1) != (c.want == decide.RetryOwn) || strings.Contains(all, "provider-retry cancel") {
			t.Errorf("%s: ran\n%s", name, all)
		}
	}
}

func TestARetryThatIsGoneOrRefusedIsNotReportedCancelled(t *testing.T) {
	for answer, want := range map[string]struct {
		owner decide.RetryOwner
		fails bool
	}{
		`{"ok":false,"error":{"code":"queued_message_not_found"}}`:                {decide.RetryAbsent, false},
		`{"ok":false,"error":{"code":"thread_host_offline","message":"PRIVATE"}}`: {decide.RetryUnproven, true},
	} {
		answers := retryAnswers("["+ownRow+"]", accepted, decided)
		answers["thread queue delete thr_lane_a qm_example1 --json"] = answer
		a, _ := fakeLanes(t, answers)
		got, err := a.CancelLaneRetry(context.Background(), "thr_lane_a")
		if got != want.owner || (err != nil) != want.fails || err != nil && strings.Contains(err.Error(), "PRIVATE") {
			t.Errorf("%s: %s %v", answer, got, err)
		}
	}
}

func TestTheLoopsOwnRetryIsCancelledOnlyAsItWasRead(t *testing.T) {
	const thread = "thr_example123"
	own := strings.ReplaceAll(ownRow, "thr_lane_a", thread)
	later := strings.Replace(own, "qm_example1", "qm_example9", 1)
	person := strings.ReplaceAll(personRow, "thr_lane_a", thread)
	for name, c := range map[string]struct {
		before, after string
		only, deleted bool
	}{
		"unchanged":                       {"[" + own + "]", "[" + own + "]", true, true},
		"a person's message arrived":      {"[" + own + "]", "[" + own + "," + person + "]", true, false},
		"another retry took its place":    {"[" + own + "]", "[" + later + "]", true, false},
		"it was sent":                     {"[" + own + "]", "[]", true, false},
		"not the only row from the start": {"[" + own + "," + person + "]", "[" + own + "," + person + "]", false, false},
	} {
		answers := map[string]string{
			"thread queue list " + thread + " --json":               c.before,
			"thread show " + thread + " --json":                     show(thread, "", "error", accepted),
			"provider-retry explain " + thread + " --json":          strings.ReplaceAll(decided, "thr_lane_a", thread),
			"thread queue delete " + thread + " qm_example1 --json": `{"ok":true}`,
			"thread queue delete " + thread + " qm_example9 --json": `{"ok":true}`,
		}
		a, calls := fakeLanes(t, answers)
		read, err := a.OwnRetry(context.Background())
		if err != nil || read.Only() != c.only || read.ID != "qm_example1" {
			t.Fatalf("%s: %+v %v", name, read, err)
		}
		answers["thread queue list "+thread+" --json"] = c.after
		cancelled, err := a.CancelOwnRetry(context.Background(), read)
		if deleted := strings.Contains(strings.Join(*calls, "\n"), "queue delete"); cancelled != c.deleted || deleted != c.deleted || err != nil {
			t.Errorf("%s: cancelled %v deleted %v %v", name, cancelled, deleted, err)
		}
	}
}

func TestInspectParkedLaneReadsPastOnlyBBsOwnRetry(t *testing.T) {
	start := now.Add(-10 * time.Minute)
	limited := `[` + at(turnStarted, start) + `,` + at(providerError("rate-limit", 429, "rate_limit_error", false), start.Add(time.Minute)) + `,` + at(turnFailed, start.Add(2*time.Minute)) + `]`
	own := strings.ReplaceAll(ownRow, "thr_lane_a", laneID)
	person := strings.ReplaceAll(personRow, "thr_lane_a", laneID)
	for name, c := range map[string]struct {
		status, queued, rows, failed string
		released                     bool
		classKnown, fails            bool
	}{
		"BB's retry":                {"error", "1", "[" + own + "]", accepted, false, true, false},
		"a message never delivered": {"error", "1", "[" + own + "]", neverTaken, false, false, false},
		"BB's retry, idle":          {"idle", "1", "[" + own + "]", "", false, false, false},
		"BB's retry, working":       {"active", "1", "[" + own + "]", accepted, false, false, false},
		"a person's message too":    {"error", "2", "[" + own + "," + person + "]", accepted, false, false, false},
		"no retry of BB's":          {"error", "1", "[" + person + "]", accepted, false, false, false},
		"no queue command":          {"error", "1", `{"ok":false,"error":{"code":"unknown_command"}}`, accepted, false, false, false},
		"unreadable queue":          {"error", "1", `{"ok":true}`, accepted, false, false, true},
		"idle":                      {"idle", "0", "[]", "", false, false, false},
		"idle after a release":      {"idle", "0", "[]", "", true, true, false},
		"in error":                  {"error", "0", "[]", accepted, false, true, false},
	} {
		a, w := newLane(t)
		w.log, w.queue = limited, c.rows
		w.explain = strings.ReplaceAll(decided, "thr_lane_a", laneID)
		w.show = laneShow(c.status, `,"queuedMessageCount":`+c.queued+c.failed)
		f, _, err := a.InspectParkedLane(context.Background(), laneID, c.released)
		if !f.Verified || f.ClassKnown != c.classKnown || c.classKnown && f.Class != decide.ErrRateLimit || (err != nil) != c.fails {
			t.Errorf("%s: %+v %v", name, f, err)
		}
	}
}

func TestLaneOptionsReadsOnlyThatLane(t *testing.T) {
	a, w := newLane(t)
	w.show = laneShow("idle", `,"queuedMessageCount":2`)
	if o := a.LaneOptions(context.Background(), laneID); !o.Read || o.State != decide.Idle || o.Queued != 2 {
		t.Fatalf("%+v", o)
	}
	w.show = strings.Replace(w.show, laneParent, "thr_example999", 1)
	if o := a.LaneOptions(context.Background(), laneID); o.Read {
		t.Fatalf("%+v", o)
	}
}
