package bb

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

func TestALaneSessionActsOnTheLaneAlone(t *testing.T) {
	a, _ := newFake(`{"thread":{"status":"idle"}}`, `[]`, false)
	a.childProviders = map[string]string{"thr_child": "claude-code", "thr_example123": "claude-code"}
	var calls [][]string
	a.run = func(_ context.Context, stdin string, args ...string) ([]byte, error) {
		calls = append(calls, append(append([]string{}, args...), stdin))
		return []byte(`{"ok":true}`), nil
	}
	for _, id := range []string{"thr_unlisted", "thr_example123", "--self", ""} {
		if _, ok := a.LaneSession(id); ok {
			t.Errorf("%q was opened", id)
		}
	}
	lane, ok := a.LaneSession("thr_child")
	if !ok {
		t.Fatal("not opened")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := lane.SetModel(ctx, "example-small", "low"); err != nil {
		t.Fatal(err)
	}
	if err := lane.Send(ctx, "Please continue.", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	if got := [][]string{
		{"thread", "update", "thr_child", "--json", "--model", "example-small", "--reasoning-level", "low", ""},
		{"thread", "tell", "thr_child", "--message-file", "-", "--mode", "auto", "--json", "Please continue."},
	}; !reflect.DeepEqual(calls, got) {
		t.Fatalf("%q", calls)
	}
	if a.cfg.Thread != "thr_example123" {
		t.Fatal("the coordinator's own thread changed")
	}
}

func TestAParkedLaneIsReadWithTheTurnThatFailed(t *testing.T) {
	start := now.Add(-20 * time.Minute)
	requested := func(id, model, effort string) string {
		return fmt.Sprintf(`{"type":"client/turn/requested","data":{"requestId":%q,"execution":{"model":%q,"reasoningLevel":%q}}}`, id, model, effort)
	}
	window := func(key string, in time.Duration) string {
		return fmt.Sprintf(`{"providerKey":%q,"status":"blocked","resetsAtMs":%d}`, key, now.Add(in).UnixMilli())
	}
	blocked := func(windows ...string) string {
		return `{"type":"provider/rateLimits/updated","data":{"rateLimits":{"status":"blocked","windows":[` + strings.Join(windows, ",") + `]}}}`
	}
	limit, network := providerError("rate-limit", 429, "rate_limit_event", false), providerError("network", nil, "network", false)
	first := []string{requested("creq_one", "example-large", "medium"), turnStarted, blocked(window("seven_day_opus", 48*time.Hour)), limit, turnFailed}
	for name, c := range map[string]struct {
		log           []string
		class         decide.ErrorClass
		model, effort string
		known         bool
		all           bool
		families      string
	}{
		"a limit":                        {first, decide.ErrRateLimit, "example-large", "medium", true, false, "opus"},
		"a request that has not started": {append(append([]string{}, first...), requested("creq_two", "example-small", "medium")), "", "", "", false, false, "opus"},
		"a network error on a later turn": {append(append([]string{}, first...), requested("creq_two", "example-large", "medium"), turnStarted, network, turnFailed),
			decide.ErrNetwork, "example-large", "medium", true, false, "opus"},
		"a later turn still working": {append(append([]string{}, first...), requested("creq_two", "example-large", "medium"), turnStarted), "", "", "", false, false, "opus"},
		"a steer to another model":   {[]string{first[0], turnStarted, requested("creq_two", "example-small", "medium"), limit, turnFailed}, decide.ErrRateLimit, "", "", true, false, ""},
		"a turn nobody requested":    {[]string{turnStarted, limit, turnFailed}, "", "", "", false, false, ""},
		"a shared window ends first": {[]string{first[0], turnStarted, blocked(window("five_hour", 2*time.Hour), window("seven_day_opus", 48*time.Hour)), limit, turnFailed},
			decide.ErrRateLimit, "example-large", "medium", true, true, "opus"},
		"two families are blocked": {[]string{first[0], turnStarted, blocked(window("seven_day_opus", 24*time.Hour), window("seven_day_sonnet", 48*time.Hour)), limit, turnFailed},
			decide.ErrRateLimit, "example-large", "medium", true, false, "opus,sonnet"},
		"a shared window comes last": {[]string{first[0], turnStarted, blocked(window("seven_day_opus", 48*time.Hour), window("five_hour", 2*time.Hour)), limit, turnFailed},
			decide.ErrRateLimit, "example-large", "medium", true, true, "opus"},
	} {
		a, w := newLane(t)
		var log []string
		for i, e := range c.log {
			log = append(log, at(e, start.Add(time.Duration(i)*time.Second)))
		}
		w.log = "[" + strings.Join(log, ",") + "]"
		w.show = laneShow("error", `,"queuedMessageCount":0,"activeBackgroundAgentCount":0,"providerId":"claude-code"`)
		p, err := a.ParkedLane(context.Background(), laneID)
		if err != nil || !p.Counted || !p.Facts.ClassKnown {
			t.Fatalf("%s: %+v %v", name, p, err)
		}
		f := p.Failure
		if f.Class != c.class || f.Model != c.model || f.Effort != c.effort || f.Turn.Known() != c.known {
			t.Errorf("%s: %+v", name, f)
		}
		spent := decide.SpentModels{}.With(p.Blocked, now)
		if spent.All != c.all || strings.Join(spent.Families, ",") != c.families {
			t.Errorf("%s: %+v", name, spent)
		}
		again, err := a.ParkedLane(context.Background(), laneID)
		if err != nil || again.Failure != f || !reflect.DeepEqual(again.Blocked, p.Blocked) {
			t.Errorf("%s: read again as %+v %v", name, again, err)
		}
	}
	a, w := newLane(t)
	w.log = "[" + strings.Join(first, ",") + "]"
	w.show = laneShow("error", `,"queuedMessageCount":0`)
	if p, err := a.ParkedLane(context.Background(), laneID); err != nil || p.Counted {
		t.Errorf("a missing count was read as none: %+v %v", p, err)
	}
}

func TestALaneIsReadAgainWithoutItsLog(t *testing.T) {
	const counts = `,"queuedMessageCount":0,"activeBackgroundAgentCount":0,"providerId":"claude-code","failedTurn":{"turnRequestId":"creq_one"}`
	show := func(status, counts string) string {
		return strings.TrimSuffix(laneShow(status, counts), "}") + `,"executionOptions":{"model":"example-large","reasoningLevel":"medium","permissionMode":"accept-edits"}}`
	}
	start := now.Add(-20 * time.Minute)
	log := []string{`{"type":"client/turn/requested","data":{"requestId":"creq_one","execution":{"model":"example-large","reasoningLevel":"medium"}}}`, turnStarted, providerError("rate-limit", 429, "rate_limit_event", false), turnFailed}
	for i, e := range log {
		log[i] = at(e, start.Add(time.Duration(i)*time.Second))
	}
	for name, c := range map[string]struct {
		edit func(*laneWorld)
		want decide.LaneStay
	}{
		"nothing changed":     {func(*laneWorld) {}, ""},
		"a message is queued": {func(w *laneWorld) { w.show = show("error", strings.Replace(counts, `Count":0`, `Count":1`, 1)) }, decide.LaneStayQueued},
		"it works again":      {func(w *laneWorld) { w.show = show("active", counts) }, decide.LaneStayNotAtLimit},
		"another turn failed": {func(w *laneWorld) { w.show = show("error", strings.Replace(counts, "creq_one", "creq_two", 1)) }, decide.LaneStayTurnUnread},
		"it asks a person": {func(w *laneWorld) {
			w.interactions = fmt.Sprintf(`[{"threadId":%q,"status":"pending"}]`, laneID)
		}, decide.LaneStayPerson},
		"questions unread": {func(w *laneWorld) { w.interactions = `{` }, decide.LaneStayUnread},
		"another parent":   {func(w *laneWorld) { w.show = strings.Replace(w.show, laneParent, "thr_other", 1) }, decide.LaneStayUnread},
		"no answer":        {func(w *laneWorld) { w.show = `{` }, decide.LaneStayUnread},
		"a missing count": {func(w *laneWorld) {
			w.show = show("error", strings.Replace(counts, `"activeBackgroundAgentCount":0,`, "", 1))
		}, decide.LaneStayUnread},
	} {
		a, w := newLane(t)
		w.show, w.log = show("error", counts), "["+strings.Join(log, ",")+"]"
		p, err := a.ParkedLane(context.Background(), laneID)
		if why := decide.LaneParked(p, "claude-code"); err != nil || why != "" {
			t.Fatalf("%s: %q %v %+v", name, why, err, p)
		}
		c.edit(w)
		w.calls = nil
		again := a.LaneNow(context.Background(), laneID, p)
		if why := decide.LaneParked(again, "claude-code"); why != c.want {
			t.Errorf("%s: %q, want %q", name, why, c.want)
		}
		if n := len(w.calls); n != 2 || !strings.HasPrefix(w.calls[1], "thread show") {
			t.Errorf("%s: asked %q", name, w.calls)
		}
	}
}

func TestBBsOwnRetryIsReadOnAParkedLane(t *testing.T) {
	own := strings.ReplaceAll(ownRow, "thr_lane_a", laneID)
	person := strings.ReplaceAll(personRow, "thr_lane_a", laneID)
	shown := func(queued int, failed string) string {
		return strings.TrimSuffix(laneShow("error", fmt.Sprintf(`,"queuedMessageCount":%d,"activeBackgroundAgentCount":0,"providerId":"claude-code"%s`, queued, failed)), "}") +
			`,"executionOptions":{"model":"example-large","reasoningLevel":"medium","permissionMode":"accept-edits"}}`
	}
	for name, c := range map[string]struct {
		rows, failed string
		queued       int
		own, log     bool
	}{
		"alone":                     {"[" + own + "]", accepted, 1, true, true},
		"beside a person's message": {"[" + own + "," + person + "]", accepted, 2, false, false},
		"a person's message":        {"[" + person + "]", accepted, 1, false, false},
		"of a turn never accepted":  {"[" + own + "]", neverTaken, 1, false, false},
	} {
		a, w := newLane(t)
		w.show, w.queue, w.explain = shown(c.queued, c.failed), c.rows, strings.ReplaceAll(decided, "thr_lane_a", laneID)
		p, err := a.ParkedLane(context.Background(), laneID)
		if err != nil || p.OnlyOwnRetry != c.own || p.Facts.ClassKnown != c.log {
			t.Fatalf("%s: %+v %v", name, p, err)
		}
		want := decide.QueuedRow{}
		if c.own {
			want = decide.QueuedRow{ID: "qm_example1", SendAt: time.UnixMilli(1795000000000).UTC()}
		}
		if p.Retry != want {
			t.Errorf("%s: %+v", name, p.Retry)
		}
		for queued, still := range map[int]bool{0: false, 1: c.own, 2: false} {
			w.show = shown(queued, c.failed)
			if again := a.LaneNow(context.Background(), laneID, p); again.OnlyOwnRetry != still || again.Facts.Queued != queued {
				t.Errorf("%s: read again with %d queued: %+v", name, queued, again)
			}
		}
		if strings.Contains(strings.Join(w.calls, "\n"), "queue delete") {
			t.Errorf("%s: reading cancelled it", name)
		}
	}
}

func TestAnIdleLanesLogIsRead(t *testing.T) {
	a, w := newLane(t)
	w.show = laneShow("idle", `,"queuedMessageCount":0,"activeBackgroundAgentCount":0,"providerId":"claude-code"`)
	p, err := a.ParkedLane(context.Background(), laneID)
	if err != nil || !p.Facts.Verified || p.Facts.Errored || !p.Facts.ClassKnown || !p.Counted || p.Options.State != decide.Idle {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestALogSaysSinceWhenTheLoginWorksAndWhenItWasBlocked(t *testing.T) {
	start := now.Add(-20 * time.Minute)
	done := `{"type":"turn/completed","data":{"providerThreadId":"p1","status":"completed"}}`
	blocked := `{"type":"provider/rateLimits/updated","data":{"rateLimits":{"status":"blocked","windows":[{"providerKey":"five_hour","status":"blocked"}]}}}`
	begun := `{"type":"turn/started","data":{"providerThreadId":"p1"}}`
	for name, c := range map[string]struct {
		log             []string
		worked, limited int
	}{
		"a finished turn":               {[]string{begun, done}, 0, -1},
		"a turn still running":          {[]string{begun}, -1, -1},
		"blocked, then a finished turn": {[]string{blocked, begun, done}, 1, 0},
		"blocked during the turn":       {[]string{begun, blocked, done}, -1, 1},
		"a failed turn after it":        {[]string{begun, done, begun, blocked, turnFailed}, 0, 3},
	} {
		a, w := newLane(t)
		var log []string
		for i, e := range c.log {
			log = append(log, at(e, start.Add(time.Duration(i)*time.Second)))
		}
		w.log = "[" + strings.Join(log, ",") + "]"
		if got := a.LaneWorkedAt(context.Background(), laneID); !got.IsZero() || len(w.calls) != 0 {
			t.Fatalf("%s: an unlisted lane was read: %v %q", name, got, w.calls)
		}
		a.childProviders = map[string]string{laneID: "claude-code"}
		when := func(i int) time.Time {
			if i < 0 {
				return time.Time{}
			}
			return start.Add(time.Duration(i) * time.Second)
		}
		if got := a.LaneWorkedAt(context.Background(), laneID); !got.Equal(when(c.worked)) {
			t.Errorf("%s: worked at %v, want %v", name, got, when(c.worked))
		}
		limits := a.loadLanes()[a.laneHash(laneID)].Cursor.blockedLimits()
		if (len(limits) == 1) != (c.limited >= 0) || len(limits) == 1 && !limits[0].At.Equal(when(c.limited)) {
			t.Errorf("%s: %+v", name, limits)
		}
	}
}
