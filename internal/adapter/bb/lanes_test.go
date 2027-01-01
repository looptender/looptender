package bb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

const (
	laneID     = "thr_lane_example1"
	laneParent = "thr_example123"
)

type laneWorld struct {
	queue                                            string
	show, interactions, log, explain, pending, retry string
	calls                                            []string
}

func laneShow(status string, extra string) string {
	return fmt.Sprintf(`{"thread":{"id":%q,"parentThreadId":%q,"status":%q%s}}`, laneID, laneParent, status, extra)
}

func newLane(t *testing.T) (*Adapter, *laneWorld) {
	t.Helper()
	start := now.Add(-10 * time.Minute)
	w := &laneWorld{
		show:         laneShow("error", `,"queuedMessageCount":0`),
		interactions: `[]`,
		log:          `[` + at(turnStarted, start) + `,` + at(providerError("network", nil, "econnreset", false), start.Add(time.Minute)) + `,` + at(turnFailed, start.Add(2*time.Minute)) + `]`,
		explain:      fmt.Sprintf(`{"threadId":%q,"diagnostic":null}`, laneID),
		pending:      `{"retries":[]}`,
		retry:        fmt.Sprintf(`{"ok":true,"threadId":%q,"delivery":"sent","turnRequestId":"req_example1","attempt":2}`, laneID),
	}
	a := New(config.BB{Thread: laneParent})
	a.now = func() time.Time { return now }
	a.WithStateDir(t.TempDir())
	a.run = func(_ context.Context, stdin string, args ...string) ([]byte, error) {
		w.calls = append(w.calls, strings.Join(args, " "))
		if stdin != "" {
			t.Errorf("%v was given stdin", args)
		}
		out := ""
		switch {
		case args[0] == "thread" && args[1] == "show":
			out = w.show
		case args[0] == "thread" && args[1] == "interactions":
			out = w.interactions
		case args[0] == "thread" && args[1] == "log":
			return pageLog(w.log, args), nil
		case args[0] == "thread" && args[1] == "queue" && args[2] == "list":
			out = w.queue
		case args[0] == "provider-retry" && args[1] == "explain":
			out = w.explain
		case args[0] == "provider-retry" && args[1] == "status":
			out = w.pending
		case args[0] == "thread" && args[1] == "retry":
			out = w.retry
		default:
			t.Errorf("unexpected bb command %v", args)
		}
		if out == "" {
			return nil, errors.New("exit status 1")
		}
		return []byte(out), nil
	}
	return a, w
}

func TestInspectLaneEstablishesEachFact(t *testing.T) {
	a, w := newLane(t)
	f := a.InspectLane(context.Background(), laneID)
	want := decide.LaneFacts{Verified: true, Errored: true, InputKnown: true, ClassKnown: true, Class: decide.ErrNetwork}
	if f != want || decide.LaneVerdictFor(f) != decide.LaneRetry {
		t.Fatalf("%+v", f)
	}
	if got := strings.Join(w.calls, "\n"); got != "thread show "+laneID+" --json\nthread interactions list "+laneID+" --json\nthread log "+laneID+" --json --after-seq 0 --limit 500" {
		t.Fatalf("calls:\n%s", got)
	}

	start := now.Add(-10 * time.Minute)
	notice := `[` + at(`{"type":"client/turn/requested","data":{"requestId":"creq_example1"}}`, start.Add(-time.Second)) + `,` + at(turnStarted, start) + `,` + at(turnFailed, start.Add(2*time.Minute)) + `,` + at(retryNotice, now.Add(-2*time.Minute)) + `]`
	for name, tc := range map[string]struct {
		change  func(w *laneWorld)
		verdict decide.LaneVerdict
	}{
		"another thread's child": {func(w *laneWorld) { w.show = strings.Replace(w.show, laneParent, "thr_example999", 1) }, decide.LaneUnverified},
		"no parent": {func(w *laneWorld) {
			w.show = fmt.Sprintf(`{"thread":{"id":%q,"parentThreadId":null,"status":"error","queuedMessageCount":0}}`, laneID)
		}, decide.LaneUnverified},
		"a different thread's status":     {func(w *laneWorld) { w.show = strings.Replace(w.show, laneID, "thr_lane_example2", 1) }, decide.LaneUnverified},
		"archived":                        {func(w *laneWorld) { w.show = laneShow("error", `,"queuedMessageCount":0,"archivedAt":1700000000000`) }, decide.LaneUnverified},
		"deleted":                         {func(w *laneWorld) { w.show = laneShow("error", `,"queuedMessageCount":0,"deletedAt":1700000000000`) }, decide.LaneUnverified},
		"status unreadable":               {func(w *laneWorld) { w.show = "" }, decide.LaneUnverified},
		"status is an error envelope":     {func(w *laneWorld) { w.show = `{"ok":false,"error":{"code":"thread_not_found"}}` }, decide.LaneUnverified},
		"status is not JSON":              {func(w *laneWorld) { w.show = "PRIVATE_LANE_TEXT" }, decide.LaneUnverified},
		"working again":                   {func(w *laneWorld) { w.show = laneShow("active", `,"queuedMessageCount":0`) }, decide.LaneNotInError},
		"idle again":                      {func(w *laneWorld) { w.show = laneShow("idle", `,"queuedMessageCount":0`) }, decide.LaneNotInError},
		"a retry is queued":               {func(w *laneWorld) { w.show = laneShow("error", `,"queuedMessageCount":1`) }, decide.LaneQueued},
		"waiting on a person":             {func(w *laneWorld) { w.interactions = fmt.Sprintf(`[{"threadId":%q,"status":"pending"}]`, laneID) }, decide.LaneWaitingPerson},
		"interactions unreadable":         {func(w *laneWorld) { w.interactions = "" }, decide.LaneWaitingPerson},
		"interactions for another thread": {func(w *laneWorld) { w.interactions = `[{"threadId":"thr_lane_example2","status":"pending"}]` }, decide.LaneWaitingPerson},
		"log unreadable":                  {func(w *laneWorld) { w.log = "{" }, decide.LaneUnknown},
		"rate limited": {func(w *laneWorld) {
			w.log = `[` + at(turnStarted, start) + `,` + at(providerError("rate-limit", 429, "rate_limit_error", false), start.Add(time.Minute)) + `]`
		}, decide.LaneRateLimited},
		"needs a login": {func(w *laneWorld) {
			w.log = `[` + at(turnStarted, start) + `,` + at(providerError("unauthorized", 401, "authentication_error", false), start.Add(time.Minute)) + `]`
		}, decide.LaneAuth},
		"overloaded": {func(w *laneWorld) {
			w.log = `[` + at(turnStarted, start) + `,` + at(providerError("overloaded", 529, "overloaded_error", false), start.Add(time.Minute)) + `]`
		}, decide.LaneRetry},
		"unknown failure": {func(w *laneWorld) {
			w.log = `[` + at(turnStarted, start) + `,` + at(providerError("unknown", nil, "unknown", false), start.Add(time.Minute)) + `]`
		}, decide.LaneRetry},
		"no error event at all": {func(w *laneWorld) { w.log = `[` + at(turnStarted, start) + `]` }, decide.LaneRetry},
		"refused by the provider's policy": {func(w *laneWorld) {
			w.log = `[` + at(turnStarted, start) + `,` + at(providerError("policy", nil, "cyberPolicy", false), start.Add(time.Minute)) + `]`
		}, decide.LaneRetry},
		"forbidden": {func(w *laneWorld) {
			w.log = `[` + at(turnStarted, start) + `,` + at(providerError("unauthorized", 403, "unknown", false), start.Add(time.Minute)) + `]`
		}, decide.LaneDeclined},
		"the provider still announces a retry": {func(w *laneWorld) { w.log = notice }, decide.LaneRetrying},
		"a retry notice BB declined": {func(w *laneWorld) {
			w.log = notice
			w.explain = fmt.Sprintf(`{"threadId":%q,"diagnostic":{"requestId":"creq_example1","observedAt":%d,"availability":{"kind":"not-routed"},"decision":{"kind":"decline","reason":"not-retryable"}}}`, laneID, start.Add(2*time.Minute).UnixMilli())
		}, decide.LaneRetry},
		"a retry notice BB declined for another request": {func(w *laneWorld) {
			w.log = notice
			w.explain = fmt.Sprintf(`{"threadId":%q,"diagnostic":{"requestId":"creq_example2","observedAt":%d,"availability":{"kind":"not-routed"},"decision":{"kind":"decline","reason":"not-retryable"}}}`, laneID, start.Add(2*time.Minute).UnixMilli())
		}, decide.LaneRetrying},
		"a retry notice that aged out": {func(w *laneWorld) {
			w.log = `[` + at(turnStarted, start.Add(-time.Hour)) + `,` + at(turnFailed, start.Add(-58*time.Minute)) + `,` + at(retryNotice, now.Add(-20*time.Minute)) + `]`
		}, decide.LaneRetry},
	} {
		a, w := newLane(t)
		tc.change(w)
		f := a.InspectLane(context.Background(), laneID)
		if got := decide.LaneVerdictFor(f); got != tc.verdict {
			t.Errorf("%s: %s, want %s (%+v)", name, got, tc.verdict, f)
		}
		for _, c := range w.calls {
			if strings.HasPrefix(c, "thread tell") || strings.HasPrefix(c, "thread stop") || strings.HasPrefix(c, "thread retry") || strings.HasPrefix(c, "thread spawn") || strings.HasPrefix(c, "thread update") {
				t.Errorf("%s: inspection ran %q", name, c)
			}
		}
	}
	for _, id := range []string{"", "not-a-thread", laneParent, "thr_x --json; rm"} {
		a, w := newLane(t)
		if f := a.InspectLane(context.Background(), id); f != (decide.LaneFacts{}) || len(w.calls) != 0 {
			t.Errorf("%q: %+v %v", id, f, w.calls)
		}
		if _, err := a.RetryLane(context.Background(), id); err == nil || len(w.calls) != 0 {
			t.Errorf("%q was retried: %v %v", id, err, w.calls)
		}
	}
}

func TestLaneSummaryFromAnEarlierBuildIsReadAgain(t *testing.T) {
	a, w := newLane(t)
	start := now.Add(-10 * time.Minute)
	w.log = `[` + at(turnStarted, start) + `,` + at(providerError("unauthorized", 403, "unknown", false), start.Add(time.Minute)) + `,` + at(turnFailed, start.Add(2*time.Minute)) + `]`
	lanes := a.loadLanes()
	lanes[a.laneHash(laneID)] = laneSummary{Cursor: Cursor{HashRefs: true, RetrySchema: 1, LastSeq: 3, Error: &errorSignal{Class: decide.ErrAuth, Seq: 2, At: start.Add(time.Minute)}}, Complete: true}
	if !a.saveLanes(lanes) {
		t.Fatal("could not save the earlier summary")
	}
	b, err := os.ReadFile(filepath.Join(a.stateDir, "bb-lanes.json"))
	if err != nil || !strings.Contains(string(b), `"retrySchema":1`) {
		t.Fatalf("the fixture is not an earlier summary: %s %v", b, err)
	}
	reread := New(config.BB{Thread: laneParent})
	reread.now, reread.run = a.now, a.run
	reread.WithStateDir(a.stateDir)
	w.calls = nil
	f := reread.InspectLane(context.Background(), laneID)
	if f.Class != decide.ErrRestricted || decide.LaneVerdictFor(f) != decide.LaneDeclined {
		t.Fatalf("after the upgrade: %+v", f)
	}
	if !strings.Contains(strings.Join(w.calls, "\n"), "--after-seq 0 ") {
		t.Fatalf("the log was not read from the start: %v", w.calls)
	}
	w.calls = nil
	reread.InspectLane(context.Background(), laneID)
	if strings.Contains(strings.Join(w.calls, "\n"), "--after-seq 0 ") {
		t.Fatalf("read from the start twice: %v", w.calls)
	}
}

func TestRetryLaneRetriesThatLaneByReference(t *testing.T) {
	a, w := newLane(t)
	res, err := a.RetryLane(context.Background(), laneID)
	if err != nil || res != (adapter.TurnRetry{Outcome: adapter.TurnRetried, Attempt: 2}) {
		t.Fatalf("%+v %v", res, err)
	}
	if len(w.calls) != 1 || w.calls[0] != "thread retry "+laneID+" --reason "+retryReason+" --json" {
		t.Fatalf("%v", w.calls)
	}
	var _ adapter.LaneRecoverer = a
}

const laneText = "PRIVATE_LANE_TEXT"

func laneLogWithText(start time.Time) string {
	events := []string{
		at(`{"type":"client/turn/requested","data":{"requestId":"creq_private1","initiator":"user","input":[{"type":"text","text":"`+laneText+`"}],"title":"`+laneText+`"}}`, start),
		at(`{"type":"turn/started","data":{"providerThreadId":"provider_private1","title":"`+laneText+`"}}`, start),
		at(`{"type":"item/started","data":{"providerThreadId":"provider_private1","item":{"id":"item_private1","type":"agentMessage","text":"`+laneText+`"}}}`, start.Add(time.Minute)),
		at(`{"type":"item/agentMessage/delta","data":{"providerThreadId":"provider_private1","itemId":"item_private1","delta":"`+laneText+`"}}`, start.Add(time.Minute)),
		at(`{"type":"item/toolCall/completed","data":{"providerThreadId":"provider_private1","output":"`+laneText+`","command":"`+laneText+`"}}`, start.Add(2*time.Minute)),
		at(`{"type":"provider/error","data":{"providerThreadId":"provider_private1","message":"`+laneText+`","detail":"`+laneText+`","willRetry":false,"errorInfo":{"category":"network","httpStatusCode":null,"providerCode":"econnreset","message":"`+laneText+`"}}}`, start.Add(3*time.Minute)),
		at(`{"type":"system/error","data":{"code":"thread_command_failed","message":"`+laneText+`","detail":"`+laneText+`"}}`, start.Add(4*time.Minute)),
		at(`{"type":"turn/completed","data":{"providerThreadId":"provider_private1","status":"failed","summary":"`+laneText+`"}}`, start.Add(5*time.Minute)),
	}
	return `[` + strings.Join(events, ",") + `]`
}

func TestLaneMessageTextIsNeverDecodedOrStored(t *testing.T) {
	a, w := newLane(t)
	w.log = laneLogWithText(now.Add(-10 * time.Minute))
	w.show = fmt.Sprintf(`{"thread":{"id":%q,"parentThreadId":%q,"status":"error","queuedMessageCount":0,"title":%q,"titleFallback":%q}}`, laneID, laneParent, laneText, laneText)
	w.interactions = fmt.Sprintf(`[{"threadId":%q,"status":"resolved","prompt":%q,"response":%q}]`, laneID, laneText, laneText)
	f := a.InspectLane(context.Background(), laneID)
	if decide.LaneVerdictFor(f) != decide.LaneRetry {
		t.Fatalf("%+v", f)
	}
	if strings.Contains(fmt.Sprintf("%+v", f), laneText) {
		t.Fatalf("facts hold lane text: %+v", f)
	}
	inMemory, _ := json.Marshal(a.lanes)
	entries, err := os.ReadDir(a.stateDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("%v %v", entries, err)
	}
	stored := string(inMemory)
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(a.stateDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		stored += string(b)
	}
	for _, private := range []string{laneText, laneID, "provider_private1", "item_private1", "creq_private1"} {
		if strings.Contains(stored, private) {
			t.Errorf("%q is kept between checks:\n%s", private, stored)
		}
	}
	if _, ok := a.lanes[a.laneHash(laneID)]; !ok || !a.lanes[a.laneHash(laneID)].Complete {
		t.Fatalf("%+v", a.lanes)
	}
}

func TestDecodedFieldsAreAnAllowlist(t *testing.T) {
	displayOnly := map[string][]string{"title": {"bb.go", "children.go", "titles.go"}, "titleFallback": {"titles.go"}, "label": {"bb.go", "failedturn.go"}}
	allowed := strings.Fields(`
		archivedAt attempt category code complete count createdAt cursor data decision deletedAt delivery
		diagnostic error errorInfo hashRefs httpStatusCode id initiator interaction item itemId kind lastEventAt lastSeq
		observedAt ok outcomes parentThreadId pending providerCode providerThread providerThreadId queuedMessageCount
		rateLimits resetsAt resetsAtMs retries retryOfRequestId retrySchema scannedAt seq status systemMessageKind
		systemMessageSubject thread threadId turnSeq turnStartedMs type willRetry windows childOutcomeSeq blocked key lanes answeringRequest
		evidence at class retryKnown activeBackgroundAgentCount turnStartSeq outputTurnSeq openTools toolsUncertain fallbackSeq turnRequests turnStarts completedNotices openOutcomeSeq
		title titleFallback label providerKey reachedReason window execution model providerId reasoningLevel turnEndedAt turnCompletedAt environment hostId lastMark requestId turnRequestKey limitModel limitSeq sharedLimit
		activity activeBackgroundCommandCount activeWorkflowCount hasPendingInteraction unfamiliar
		lastTurn nextRequest blockedWindows request start effort failedTurn turnRequestId limitAt workedAt`)
	want := map[string]bool{}
	for _, tag := range allowed {
		want[tag] = true
	}
	got := map[string]bool{}
	sites := map[string][]string{}
	fset := token.NewFileSet()
	for _, file := range []string{"cursor.go", "lanes.go", "retry_plugin.go", "children.go", "wake.go", "bb.go", "titles.go", "lanemodel.go", "failedturn.go", "lanemove.go"} {
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			field, ok := n.(*ast.Field)
			if !ok || field.Tag == nil {
				return true
			}
			tag := reflect.StructTag(strings.Trim(field.Tag.Value, "`")).Get("json")
			if id, ok := field.Type.(*ast.Ident); ok && id.Name == "fallbackReason" && tag == "reason" {
				return true
			}
			if name := strings.Split(tag, ",")[0]; name != "" && name != "-" {
				got[name] = true
				if _, ok := displayOnly[name]; ok {
					sites[name] = append(sites[name], file)
				}
			}
			return true
		})
	}
	var unexpected, unused []string
	for tag := range got {
		if !want[tag] {
			unexpected = append(unexpected, tag)
		}
	}
	for tag := range want {
		if !got[tag] {
			unused = append(unused, tag)
		}
	}
	sort.Strings(unexpected)
	sort.Strings(unused)
	if len(unexpected) > 0 || len(unused) > 0 {
		t.Fatalf("the BB adapter decodes fields %v that are not in the allowlist, and the allowlist names %v that it does not decode. A field that can hold message text, a title or tool output is added only with a named, display-only use recorded here.", unexpected, unused)
	}
	if k := reflect.TypeFor[fallbackReason]().Kind(); k != reflect.Bool {
		t.Fatalf("fallbackReason is a %s; it must stay a bool", k)
	}
	for _, text := range []string{"text", "message", "content", "delta", "input", "output", "detail", "prompt", "body", "summary", "reason", "command", "response"} {
		if got[text] {
			t.Errorf("the BB adapter decodes %q", text)
		}
	}
	for tag, files := range displayOnly {
		got := append([]string{}, sites[tag]...)
		sort.Strings(got)
		if !reflect.DeepEqual(got, files) {
			t.Errorf("%q is decoded in %v; its display-only uses are in %v", tag, got, files)
		}
	}
}

func TestLongLaneLogIsReadAcrossChecks(t *testing.T) {
	a, w := newLane(t)
	start := now.Add(-time.Hour)
	events := []string{at(turnStarted, start)}
	for i := 0; i < lanePages*pageSize+20; i++ {
		events = append(events, at(`{"type":"item/toolCall/completed","data":{}}`, start.Add(time.Second)))
	}
	events = append(events, at(providerError("network", nil, "econnreset", false), now.Add(-30*time.Minute)), at(turnFailed, now.Add(-29*time.Minute)))
	w.log = `[` + strings.Join(events, ",") + `]`
	f := a.InspectLane(context.Background(), laneID)
	if decide.LaneVerdictFor(f) != decide.LaneUnknown || f.ClassKnown {
		t.Fatalf("first check: %+v", f)
	}
	logCalls := 0
	for _, c := range w.calls {
		if strings.HasPrefix(c, "thread log") {
			logCalls++
		}
	}
	if logCalls != lanePages {
		t.Fatalf("%d log pages read", logCalls)
	}
	b := New(config.BB{Thread: laneParent})
	b.now, b.run = a.now, a.run
	b.WithStateDir(a.stateDir)
	w.calls = nil
	f = b.InspectLane(context.Background(), laneID)
	if decide.LaneVerdictFor(f) != decide.LaneRetry || f.Class != decide.ErrNetwork {
		t.Fatalf("second check: %+v", f)
	}
	if !strings.Contains(strings.Join(w.calls, "\n"), fmt.Sprintf("--after-seq %d ", lanePages*pageSize-1)) {
		t.Fatalf("did not continue from the saved progress:\n%s", strings.Join(w.calls, "\n"))
	}
}

func TestLaneHashesAreKeyedPerLoopAndForgotten(t *testing.T) {
	a, _ := newLane(t)
	b, _ := newLane(t)
	if f := a.InspectLane(context.Background(), laneID); decide.LaneVerdictFor(f) != decide.LaneRetry {
		t.Fatalf("%+v", f)
	}
	b.InspectLane(context.Background(), laneID)
	ha, hb := a.laneHash(laneID), b.laneHash(laneID)
	if ha == hb || len(ha) != 24 {
		t.Fatalf("the same lane is filed as %q in two loops (%q)", ha, hb)
	}
	path := filepath.Join(a.stateDir, "bb-lanes.json")
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	unkeyed := decide.ChildHashes([]string{laneID})[0]
	if !strings.Contains(string(stored), ha) || strings.Contains(string(stored), unkeyed) || strings.Contains(string(stored), hb) {
		t.Fatalf("%s", stored)
	}
	again := New(config.BB{Thread: laneParent})
	again.WithStateDir(a.stateDir)
	if again.laneHash(laneID) != ha || !again.loadLanes()[ha].Complete {
		t.Fatal("the key or the summary did not survive a restart")
	}
	if err := os.WriteFile(path, []byte(`{"`+ha+`":{"cursor":{"lastSeq":3},"complete":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	old := New(config.BB{Thread: laneParent})
	old.WithStateDir(a.stateDir)
	if old.laneHash(laneID) == ha || len(old.loadLanes()) != 0 {
		t.Fatal("an unkeyed file was read as lane summaries")
	}
	a.ForgetLanes()
	if _, err := os.Stat(path); !os.IsNotExist(err) || a.lanes != nil || a.laneKey != nil {
		t.Fatalf("lane summaries were kept: %v", err)
	}
}

func TestWholeLaneLogIsReadInOneInspection(t *testing.T) {
	a, w := newLane(t)
	a.WithStateDir("")
	a.WithLanePages(FullLanePages)
	start := now.Add(-time.Hour)
	events := []string{at(turnStarted, start)}
	for i := 0; i < 2*lanePages*pageSize; i++ {
		events = append(events, at(`{"type":"item/toolCall/completed","data":{}}`, start.Add(time.Second)))
	}
	events = append(events, at(providerError("rate-limit", nil, "usageLimitExceeded", false), now.Add(-30*time.Minute)), at(turnFailed, now.Add(-29*time.Minute)))
	w.log = `[` + strings.Join(events, ",") + `]`
	f := a.InspectLane(context.Background(), laneID)
	if !f.ClassKnown || f.Class != decide.ErrRateLimit {
		t.Fatalf("%+v", f)
	}
}

func TestSuccessorInspectorKeepsItsProgressBetweenChecks(t *testing.T) {
	a, w := newLane(t)
	start := now.Add(-time.Hour)
	events := []string{at(turnStarted, start)}
	for i := 0; i < 2*lanePages*pageSize; i++ {
		events = append(events, at(`{"type":"item/toolCall/completed","data":{}}`, start.Add(time.Second)))
	}
	events = append(events, at(providerError("rate-limit", nil, "usageLimitExceeded", false), now.Add(-30*time.Minute)), at(turnFailed, now.Add(-29*time.Minute)))
	w.log = `[` + strings.Join(events, ",") + `]`
	dir := t.TempDir()
	check := func() (decide.LaneFacts, int) {
		b := NewSuccessorInspector("", laneParent, dir)
		b.now, b.run = a.now, a.run
		if b.InspectionPages() != FullLanePages || b.LaneSummaryFile() != filepath.Join(dir, SuccessorLanesName) {
			t.Fatalf("%d %s", b.InspectionPages(), b.LaneSummaryFile())
		}
		w.calls = nil
		f := b.InspectLane(context.Background(), laneID)
		pages := 0
		for _, c := range w.calls {
			if strings.HasPrefix(c, "thread log") {
				pages++
			}
		}
		return f, pages
	}
	f, pages := check()
	if !f.ClassKnown || f.Class != decide.ErrRateLimit || pages <= lanePages {
		t.Fatalf("first check: %d pages, %+v", pages, f)
	}
	f, pages = check()
	if !f.ClassKnown || f.Class != decide.ErrRateLimit || pages != 1 {
		t.Fatalf("second check: %d pages, %+v", pages, f)
	}
	if _, err := os.Stat(filepath.Join(dir, "bb-lanes.json")); !os.IsNotExist(err) {
		t.Fatalf("the loop's own lane summaries were written: %v", err)
	}
	if NewSuccessorInspector("", laneParent, "").LaneSummaryFile() != "" {
		t.Fatal("summaries kept without a state directory")
	}
}

func TestSuccessorInspectorRereadsALogThatShrankOrChanged(t *testing.T) {
	limitLog := func(n int, last string, ended time.Time) string {
		start := now.Add(-time.Hour)
		events := []string{at(turnStarted, start)}
		for i := 0; i < n; i++ {
			events = append(events, at(`{"type":"item/toolCall/completed","data":{}}`, start.Add(time.Second)))
		}
		return `[` + strings.Join(append(events, at(last, ended.Add(-time.Minute)), at(turnFailed, ended)), ",") + `]`
	}
	for name, second := range map[string]string{
		"shrank":  `[` + at(turnStarted, now.Add(-10*time.Minute)) + `,` + at(providerError("auth", nil, "unauthorized", false), now.Add(-9*time.Minute)) + `,` + at(turnFailed, now.Add(-8*time.Minute)) + `]`,
		"changed": limitLog(4000, providerError("auth", nil, "unauthorized", false), now.Add(-5*time.Minute)),
	} {
		a, w := newLane(t)
		w.log = limitLog(4000, providerError("rate-limit", nil, "usageLimitExceeded", false), now.Add(-29*time.Minute))
		dir := t.TempDir()
		check := func() decide.LaneFacts {
			b := NewSuccessorInspector("", laneParent, dir)
			b.now, b.run = a.now, a.run
			return b.InspectLane(context.Background(), laneID)
		}
		if f := check(); !f.ClassKnown || f.Class != decide.ErrRateLimit {
			t.Fatalf("%s: first check %+v", name, f)
		}
		w.log = second
		if f := check(); !f.ClassKnown || f.Class != decide.ErrAuth {
			t.Fatalf("%s: second check %+v", name, f)
		}
	}
}

func TestSuccessorLaneSummariesArePrunedAndForgotten(t *testing.T) {
	a, _ := newLane(t)
	dir := t.TempDir()
	b := NewSuccessorInspector("", laneParent, dir)
	b.now, b.run = a.now, a.run
	if f := b.InspectLane(context.Background(), laneID); !f.ClassKnown {
		t.Fatalf("%+v", f)
	}
	if len(b.loadLanes()) != 1 {
		t.Fatal("no summary kept")
	}
	b.KeepLanes([]string{"thr_lane_other"})
	c := NewSuccessorInspector("", laneParent, dir)
	if len(c.loadLanes()) != 0 {
		t.Fatal("a lane no longer kept is still filed")
	}
	ForgetSuccessorLanes(dir)
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

func TestLaneSummarySaveRemovesTempsACrashedWriterLeft(t *testing.T) {
	a, _ := newLane(t)
	dir := t.TempDir()
	b := NewSuccessorInspector("", laneParent, dir)
	b.now, b.run = a.now, a.run
	p := filepath.Join(dir, SuccessorLanesName)
	crashed := p + ".111111.tmp"
	inUse := p + ".222222.tmp"
	for _, f := range []string{crashed, inUse} {
		if err := os.WriteFile(f, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * staleTempAge)
	if err := os.Chtimes(crashed, old, old); err != nil {
		t.Fatal(err)
	}
	if f := b.InspectLane(context.Background(), laneID); !f.ClassKnown {
		t.Fatalf("%+v", f)
	}
	if _, err := os.Stat(crashed); !os.IsNotExist(err) {
		t.Fatalf("a crashed writer's temp file is still there: %v", err)
	}
	if _, err := os.Stat(inUse); err != nil {
		t.Fatalf("a concurrent writer's fresh temp file was removed: %v", err)
	}
	left, _ := filepath.Glob(p + ".*.tmp")
	if len(left) != 1 {
		t.Fatalf("temp files after a save: %v", left)
	}
}

func TestInspectLaneRequiresUnambiguousShow(t *testing.T) {
	show := laneShow("error", `,"queuedMessageCount":0`)
	for name, body := range map[string]string{
		"duplicate envelope":       `{"thread":{},` + show[1:],
		"aliased envelope":         strings.Replace(show, "thread", "Thread", 1),
		"failed envelope":          `{"ok":false,` + show[1:],
		"ambiguous success":        `{"ok":false,"ok":true,` + show[1:],
		"error alongside thread":   `{"error":{},` + show[1:],
		"duplicate identity":       laneShow("error", `,"queuedMessageCount":0,"id":"thr_lane_example1"`),
		"ambiguous parent":         strings.Replace(show, `"parentThreadId"`, `"parentThreadId":"thr_other","parentThreadId"`, 1),
		"aliased parent":           strings.Replace(show, "parentThreadId", "ParentThreadId", 1),
		"aliased status":           laneShow("active", `,"queuedMessageCount":0,"Status":"error"`),
		"escaped duplicate status": laneShow("idle", `,"queuedMessageCount":0,"statu\u0073":"error"`),
		"archive":                  laneShow("error", `,"queuedMessageCount":0,"archivedAt":1,"archivedAt":null`),
		"deletion":                 laneShow("error", `,"queuedMessageCount":0,"DeletedAt":null`),
		"alias masks queued":       laneShow("error", `,"queuedMessageCount":2,"QueuedMessageCount":0`),
		"missing queue":            laneShow("error", ""),
		"null queue":               laneShow("error", `,"queuedMessageCount":null`),
		"negative queue":           laneShow("error", `,"queuedMessageCount":-1`),
		"pending flag":             laneShow("error", `,"queuedMessageCount":0,"hasPendingInteraction":true`),
		"malformed flag":           laneShow("error", `,"queuedMessageCount":0,"hasPendingInteraction":0`),
	} {
		t.Run(name, func(t *testing.T) {
			a, w := newLane(t)
			w.show = body
			f := a.InspectLane(context.Background(), laneID)
			if decide.LaneVerdictFor(f) == decide.LaneRetry || f.WaitingOnPerson || f.ClassKnown {
				t.Fatalf("disputed show accepted: %+v", f)
			}
		})
	}
	a, w := newLane(t)
	w.show = strings.Replace(show, `"status"`, `"extra":1,"extra":2,"statu\u0073"`, 1)
	if f := a.InspectLane(context.Background(), laneID); decide.LaneVerdictFor(f) != decide.LaneRetry {
		t.Fatalf("valid lane rejected: %+v", f)
	}
}

func TestRetryNeedsKnownInputAtBothReads(t *testing.T) {
	for _, tc := range []struct {
		name, initial, final string
		want                 decide.LaneVerdict
		pending              bool
	}{
		{"unverified first", "null", "[]", decide.LaneWaitingPerson, false},
		{"resolving first", `[{"threadId":"thr_lane_example1","status":"resolving"}]`, "[]", decide.LaneWaitingPerson, false},
		{"pending last", "null", `[42,{"threadId":"thr_lane_example1","status":"pending"}]`, decide.LaneWaitingPerson, true},
		{"both clear", "[]", "[]", decide.LaneRetry, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, w := newLane(t)
			run := a.run
			a.run = func(ctx context.Context, stdin string, args ...string) ([]byte, error) {
				if args[1] == "list" {
					return []byte(`[{"id":"thr_lane_example1"}]`), nil
				}
				return run(ctx, stdin, args...)
			}
			ctx := context.Background()
			w.interactions = tc.initial
			a.childWork(ctx)
			w.interactions = tc.final
			f := a.InspectLane(ctx, laneID)
			if decide.LaneVerdictFor(f) != tc.want || f.WaitingOnPerson != tc.pending {
				t.Fatalf("inspection %+v", f)
			}
			w.interactions = "[]"
			a.childWork(ctx)
			if f := a.InspectLane(ctx, laneID); decide.LaneVerdictFor(f) != decide.LaneRetry {
				t.Fatalf("next check %+v", f)
			}
		})
	}
}

func TestRetryChecksBackgroundAgentsAgainstDiscovery(t *testing.T) {
	const zero = `,"activeBackgroundAgentCount":0`
	const one = `,"activeBackgroundAgentCount":1`
	for _, tc := range []struct {
		name, listed, first, final string
		want                       decide.LaneVerdict
	}{
		{"sparse", "", "", "", decide.LaneRetry},
		{"unchanged", "1", one, one, decide.LaneRetry},
		{"explicit zero", "", zero, zero, decide.LaneRetry},
		{"missing after show", "", zero, "", decide.LaneUnverified},
		{"missing after list", "0", "", "", decide.LaneUnverified},
		{"new agents", "", "", one, decide.LaneUnverified},
		{"changed", "1", one, zero, decide.LaneUnverified},
		{"negative", "0", zero, `,"activeBackgroundAgentCount":-1`, decide.LaneUnverified},
		{"fraction", "0", zero, `,"activeBackgroundAgentCount":0.1`, decide.LaneUnverified},
		{"null", "0", zero, `,"activeBackgroundAgentCount":null`, decide.LaneUnverified},
		{"string", "0", zero, `,"activeBackgroundAgentCount":"0"`, decide.LaneUnverified},
		{"duplicate", "0", zero, one + zero, decide.LaneUnverified},
		{"alias", "0", zero, `,"ActiveBackgroundAgentCount":0`, decide.LaneUnverified},
		{"escaped alias", "0", zero, `,"\u0041ctiveBackgroundAgentCount":0` + zero, decide.LaneUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, w := newLane(t)
			run := a.run
			a.run = func(ctx context.Context, stdin string, args ...string) ([]byte, error) {
				if args[1] == "list" {
					extra := ""
					if tc.listed != "" {
						extra = `,"activity":{"activeBackgroundAgentCount":` + tc.listed + `}`
					}
					return fmt.Appendf(nil, `[{"id":%q%s}]`, laneID, extra), nil
				}
				return run(ctx, stdin, args...)
			}
			ctx := context.Background()
			w.show = laneShow("error", `,"queuedMessageCount":0`+tc.first)
			if _, unknown, _, errored, _ := a.childWork(ctx); unknown || len(errored) != 1 {
				t.Fatalf("discovery unknown=%v errored=%v", unknown, errored)
			}
			w.show = laneShow("error", `,"queuedMessageCount":0`+tc.final)
			f := a.InspectLane(ctx, laneID)
			if decide.LaneVerdictFor(f) != tc.want || f.WaitingOnPerson || f.ClassKnown != (tc.want == decide.LaneRetry) {
				t.Fatalf("inspection %+v", f)
			}
			w.interactions = fmt.Sprintf(`[false,{"threadId":%q,"status":"pending"}]`, laneID)
			if f := a.InspectLane(ctx, laneID); !f.Verified || !f.WaitingOnPerson || f.ClassKnown || decide.LaneVerdictFor(f) != decide.LaneWaitingPerson {
				t.Fatalf("lost pending input %+v", f)
			}
		})
	}
}

func TestALaneIsNotLimitedByAReadingOfTheModelItLeft(t *testing.T) {
	start := now.Add(-20 * time.Minute)
	requested := func(model string) string {
		return fmt.Sprintf(`{"type":"client/turn/requested","data":{"requestId":"creq_example","execution":{"model":%q}}}`, model)
	}
	blocked := fmt.Sprintf(`{"type":"provider/rateLimits/updated","data":{"rateLimits":{"status":"blocked","windows":[{"providerKey":"seven_day_example","status":"blocked","resetsAtMs":%d}]}}}`, now.Add(9*time.Hour).UnixMilli())
	for model, want := range map[string]decide.ErrorClass{"claude-example-large": decide.ErrRateLimit, "claude-example-small": decide.ErrNetwork} {
		a, w := newLane(t)
		w.log = `[` + strings.Join([]string{at(requested("claude-example-large"), start), at(turnStarted, start), at(blocked, start.Add(time.Minute)),
			at(requested(model), start.Add(2*time.Minute)), at(turnStarted, start.Add(2*time.Minute)),
			at(providerError("network", nil, "network", false), start.Add(3*time.Minute)), at(turnFailed, start.Add(3*time.Minute))}, ",") + `]`
		if f := a.InspectLane(context.Background(), laneID); f.Class != want || f.ResetsAt.IsZero() != (want == decide.ErrNetwork) {
			t.Errorf("%s: %+v", model, f)
		}
	}
}
