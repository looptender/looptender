package bb

import (
	"context"
	"errors"
	"strings"
	"testing"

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
		"only a person's message":      {"[" + personRow + "]", accepted, decided, decide.RetryAbsent, false},
		"nothing queued":               {"[]", accepted, decided, decide.RetryGone, false},
		"another thread's decision":    {"[" + ownRow + "]", accepted, strings.Replace(decided, "thr_lane_a", "thr_other", 1), decide.RetryUnproven, false},
		"never accepted":               {"[" + ownRow + "]", neverTaken, decided, decide.RetryUndelivered, false},
		"superseded":                   {"[" + overtakenRow + "]", accepted, decided, decide.RetrySuperseded, false},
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
		`{"ok":false,"error":{"code":"queued_message_not_found"}}`:                {decide.RetryGone, false},
		`{"ok":false,"error":{"code":"invalid_request"}}`:                         {decide.RetryUnproven, true},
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

func TestTheQueueIsReadAgainRightBeforeAndAfterTheDelete(t *testing.T) {
	moved := strings.Replace(ownRow, "1795000000000", "1795003600000", 1)
	const list, remove = "thread queue list thr_lane_a --json", "thread queue delete thr_lane_a qm_example1 --json"
	for name, c := range map[string]struct {
		second, third string
		refused       bool
		want          decide.RetryOwner
		fails         bool
		deletes       int
	}{
		"unchanged":                         {"[" + ownRow + "]", "", false, decide.RetryOwn, false, 1},
		"a person moved it meanwhile":       {"[" + moved + "]", "", false, decide.RetryUnproven, false, 0},
		"it is already being sent":          {"[" + strings.Replace(ownRow, "scheduled", "claimed", 1) + "]", "", false, decide.RetryUnproven, false, 0},
		"BB sent it meanwhile":              {"[]", "", false, decide.RetryGone, false, 0},
		"the second reading fails":          {`{"not":"rows"}`, "", false, decide.RetryUnproven, true, 0},
		"gone when the delete is refused":   {"[" + ownRow + "]", "[]", true, decide.RetryGone, false, 1},
		"there after a refused delete":      {"[" + ownRow + "]", "[" + ownRow + "]", true, decide.RetryUnproven, true, 1},
		"unreadable after a refused delete": {"[" + ownRow + "]", `{"not":"rows"}`, true, decide.RetryUnproven, true, 1},
	} {
		answers := retryAnswers("["+ownRow+"]", accepted, decided)
		if c.refused {
			answers[remove] = `{"ok":false,"error":{"code":"invalid_request","message":"PRIVATE"}}`
		}
		a, calls := fakeLanes(t, answers)
		run, lists := a.run, 0
		a.run = func(ctx context.Context, stdin string, args ...string) ([]byte, error) {
			if strings.Join(args, " ") == list {
				lists++
				answers[list] = []string{"[" + ownRow + "]", c.second, c.third}[lists-1]
			}
			return run(ctx, stdin, args...)
		}
		got, err := a.CancelLaneRetry(context.Background(), "thr_lane_a")
		if got != c.want || (err != nil) != c.fails || err != nil && strings.Contains(err.Error(), "PRIVATE") {
			t.Errorf("%s: %s %v", name, got, err)
		}
		n := len(*calls)
		if deletes := strings.Count(strings.Join(*calls, "\n"), "queue delete"); deletes != c.deletes || deletes == 1 && !c.refused && ((*calls)[n-1] != remove || (*calls)[n-2] != list) {
			t.Errorf("%s: ran\n%s", name, strings.Join(*calls, "\n"))
		}
	}
}

func TestAnotherThreadsFailedTurnProvesNothing(t *testing.T) {
	answers := retryAnswers("["+ownRow+"]", accepted, decided)
	answers["thread show thr_lane_a --json"] = show("thr_other", "thr_example123", "error", accepted)
	a, calls := fakeLanes(t, answers)
	if got, err := a.CancelLaneRetry(context.Background(), "thr_lane_a"); got != decide.RetryUnproven || err != nil || strings.Contains(strings.Join(*calls, "\n"), "queue delete") {
		t.Fatalf("%s %v %v", got, err, *calls)
	}
}
