package bb

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func TestPendingProviderRetriesCountsOnlyThisThreads(t *testing.T) {
	for name, c := range map[string]struct {
		answer string
		err    error
		want   int
		at     time.Time
		failed bool
	}{
		"one":               {`{"retries":[{"threadId":"thr_example123","queuedMessageId":"qm_example1"}]}`, nil, 1, time.Time{}, false},
		"the earliest time": {`{"retries":[{"threadId":"thr_example123","sendAt":1795003600000},{"threadId":"thr_example123","sendAt":1795000000000}]}`, nil, 2, time.UnixMilli(1795000000000), false},
		"a time as text":    {`{"retries":[{"threadId":"thr_example123","sendAt":"2026-11-18T10:00:00Z"}]}`, nil, 1, time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC), false},
		"one time unknown":  {`{"retries":[{"threadId":"thr_example123","sendAt":1795000000000},{"threadId":"thr_example123","sendAt":null}]}`, nil, 2, time.Time{}, false},
		"none":              {`{"retries":[]}`, nil, 0, time.Time{}, false},
		"another thread":    {`{"retries":[{"threadId":"thr_example_other"}]}`, nil, 0, time.Time{}, true},
		"no list":           {`{"ok":true}`, nil, 0, time.Time{}, true},
		"not JSON":          {`fictional`, nil, 0, time.Time{}, true},
		"no plugin":         {`{"ok":false,"error":{"code":"unknown_command"}}`, errors.New("exit 1"), 0, time.Time{}, true},
		"bb failed":         {``, errors.New("exit 1"), 0, time.Time{}, true},
	} {
		a := New(config.BB{Thread: "thr_example123"})
		got := ""
		a.run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
			got = strings.Join(args, " ")
			return []byte(c.answer), c.err
		}
		n, err := a.PendingProviderRetries(context.Background())
		if got != "provider-retry status thr_example123 --json" || n.Count != c.want || !n.NextAt.Equal(c.at) || (err != nil) != c.failed {
			t.Errorf("%s: %q %+v %v", name, got, n, err)
		}
	}
}

func TestInspectParkedLaneReadsPastOnlyBBsOwnRetry(t *testing.T) {
	start := now.Add(-10 * time.Minute)
	limited := `[` + at(turnStarted, start) + `,` + at(providerError("rate-limit", 429, "rate_limit_error", false), start.Add(time.Minute)) + `,` + at(turnFailed, start.Add(2*time.Minute)) + `]`
	one := `{"retries":[{"threadId":"` + laneID + `","sendAt":1795003600000}]}`
	for name, c := range map[string]struct {
		status, queued, pending string
		released                bool
		classKnown, failed      bool
	}{
		"BB's retry":             {"error", "1", one, false, true, false},
		"BB's retry, idle":       {"idle", "1", one, false, true, false},
		"BB's retry, working":    {"active", "1", one, false, false, false},
		"a person's message too": {"error", "2", one, false, false, false},
		"no retry of BB's":       {"error", "1", `{"retries":[]}`, false, false, false},
		"no retry plugin":        {"error", "1", `{"ok":false,"error":{"code":"unknown_command"}}`, false, false, false},
		"unreadable retries":     {"error", "1", `{"ok":true}`, false, false, true},
		"idle":                   {"idle", "0", one, false, false, false},
		"idle after a release":   {"idle", "0", one, true, true, false},
		"in error":               {"error", "0", one, false, true, false},
	} {
		a, w := newLane(t)
		w.log, w.pending = limited, c.pending
		w.show = laneShow(c.status, `,"queuedMessageCount":`+c.queued)
		f, _, err := a.InspectParkedLane(context.Background(), laneID, c.released)
		if !f.Verified || f.ClassKnown != c.classKnown || c.classKnown && f.Class != decide.ErrRateLimit || (err != nil) != c.failed {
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
