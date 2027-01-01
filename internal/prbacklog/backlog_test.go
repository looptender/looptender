package prbacklog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

var at = time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)

func policy() Policy {
	return Policy{Repo: "example/project", MaxOpen: 2, Interval: 15 * time.Minute, MaxAge: time.Hour, HeldLabel: "workflow-held", SupersededLabel: "workflow-superseded"}
}
func pr(n int) map[string]any {
	return map[string]any{"number": n, "createdAt": at.Add(-time.Hour), "updatedAt": at.Add(-time.Minute), "additions": 12, "deletions": 3, "changedFiles": 2, "isDraft": false, "baseRefName": "main", "headRefName": fmt.Sprintf("cb/example-%d", n), "headRepository": map[string]any{"nameWithOwner": "example/project"}, "mergeStateStatus": "CLEAN", "reviewDecision": "APPROVED", "labels": map[string]any{"totalCount": 0, "nodes": []any{}}}
}
func response(total int, next bool, cursor string, prs ...map[string]any) []byte {
	nodes := []any{}
	for _, v := range prs {
		nodes = append(nodes, v)
	}
	b, _ := json.Marshal(map[string]any{"data": map[string]any{"repository": map[string]any{"nameWithOwner": "example/project", "pullRequests": map[string]any{"totalCount": total, "pageInfo": map[string]any{"hasNextPage": next, "endCursor": cursor}, "nodes": nodes}}}})
	return b
}
func countResponse(n int) []byte {
	return []byte(fmt.Sprintf(`{"data":{"repository":{"nameWithOwner":"example/project","pullRequests":{"totalCount":%d}}}}`, n))
}
func collect(t *testing.T, p Policy, pages ...[]byte) Report {
	t.Helper()
	calls := 0
	r := Collect(context.Background(), func(ctx context.Context, args ...string) ([]byte, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("missing deadline")
		}
		joined := strings.Join(args, " ")
		if calls == 0 && (strings.Contains(joined, "nodes") || !strings.Contains(joined, "totalCount")) {
			t.Fatal(joined)
		}
		if calls > 0 && !strings.Contains(joined, fmt.Sprintf("pullRequests(first:%d,", pageSize)) {
			t.Fatal(joined)
		}
		for _, bad := range []string{"mutation", "title", "body", "comments", "statusCheckRollup"} {
			if strings.Contains(joined, bad) {
				t.Fatalf("unwanted query %s", bad)
			}
		}
		if !strings.Contains(joined, "--hostname github.com") || !strings.Contains(joined, "owner=example") {
			t.Fatal(joined)
		}
		if calls >= len(pages) {
			t.Fatal("unexpected extra query")
		}
		b := pages[calls]
		calls++
		return b, nil
	}, p, func() time.Time { return at })
	if calls != len(pages) {
		t.Fatalf("calls %d want %d", calls, len(pages))
	}
	return r
}
func TestInventoryThresholdAndPrivacy(t *testing.T) {
	p := policy()
	a, b := pr(1), pr(2)
	a["labels"] = map[string]any{"totalCount": 2, "nodes": []any{map[string]any{"name": "workflow-held"}, map[string]any{"name": "workflow-superseded"}}}
	a["isDraft"] = true
	b["baseRefName"] = "cb/example-1"
	b["mergeStateStatus"] = "BEHIND"
	r := collect(t, p, countResponse(2), response(2, true, "second", a), response(2, false, "", b))
	if !r.Complete || r.Summary.Open != 2 || r.Summary.Draft != 1 || r.Summary.Held != 1 || r.Summary.Superseded != 1 || r.Summary.Dependencies != 1 || r.Summary.Blocked != 2 || len(r.Rows[1].DependsOn) != 1 || r.Rows[1].DependsOn[0] != 1 {
		t.Fatalf("%+v %+v", r, r.Summary)
	}
	c := Update(nil, p, r, at)
	text, _ := Notice(p, c, at)
	if !strings.Contains(text, "integration_first") || !strings.Contains(text, "explicit reason") {
		t.Fatal(text)
	}
	raw, _ := json.Marshal(c)
	for _, s := range []string{"example/project", "cb/example-1", "workflow-held", "workflow-superseded", "number", "APPROVED"} {
		if strings.Contains(string(raw), s) {
			t.Fatalf("private field retained: %s", raw)
		}
	}
}
func TestInventoryUnknownBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name  string
		pages [][]byte
		code  string
	}{
		{"null", [][]byte{[]byte(`{"data":{"repository":null}}`)}, "invalid_response"},
		{"graphql-error", [][]byte{[]byte(`{"errors":[{"message":"private-secret"}],"data":null}`)}, "invalid_response"},
		{"changed", [][]byte{countResponse(2), response(2, true, "second", pr(1)), response(1, false, "", pr(2))}, "inventory_changed"},
		{"duplicate", [][]byte{countResponse(2), response(2, true, "second", pr(1)), response(2, false, "", pr(1))}, "inventory_changed"},
		{"missing", [][]byte{countResponse(1), response(1, false, "")}, "inventory_changed"},
		{"cursor", [][]byte{countResponse(2), response(2, true, "", pr(1))}, "invalid_response"},
		{"labels", func() [][]byte {
			v := pr(1)
			v["labels"] = map[string]any{"totalCount": 101, "nodes": []any{}}
			return [][]byte{countResponse(1), response(1, false, "", v)}
		}(), "partial_labels"},
		{"required", func() [][]byte {
			v := pr(1)
			delete(v, "additions")
			return [][]byte{countResponse(1), response(1, false, "", v)}
		}(), "invalid_response"},
		{"cap", [][]byte{countResponse(501)}, "inventory_capped"},
		{"missing count", [][]byte{[]byte(`{"data":{"repository":{"nameWithOwner":"example/project","pullRequests":{}}}}`)}, "invalid_response"},
		{"negative count", [][]byte{countResponse(-1)}, "invalid_response"},
		{"changed after count", [][]byte{countResponse(2), response(1, false, "", pr(1))}, "inventory_changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := policy()
			p.MaxOpen = 5000
			r := collect(t, p, tc.pages...)
			if r.Complete || r.Failure != tc.code || r.Summary != nil {
				t.Fatalf("%+v", r)
			}
			text, _ := Notice(p, Update(nil, p, r, at), at)
			known := tc.name == "cap" || tc.name == "cursor" || tc.name == "labels" || tc.name == "required"
			if strings.Contains(text, "below_threshold") != known || strings.Contains(text, "private-secret") {
				t.Fatal(text)
			}
		})
	}
}
func TestZeroForeignDependencyAndUnknownStates(t *testing.T) {
	r := collect(t, policy(), response(0, false, ""))
	if !r.Complete || r.Summary == nil || r.Summary.Open != 0 {
		t.Fatal(r)
	}
	a, b := pr(1), pr(2)
	a["headRepository"] = map[string]any{"nameWithOwner": "other/project"}
	b["baseRefName"] = "cb/example-1"
	b["mergeStateStatus"] = "NEW_STATUS"
	b["reviewDecision"] = nil
	r = collect(t, policy(), countResponse(2), response(2, false, "", a, b))
	if !r.Complete || r.Summary.Dependencies != 0 || r.Summary.Unknown != 1 {
		t.Fatal(r)
	}
}
func TestQueryFailureIsBoundedAndSanitized(t *testing.T) {
	calls := 0
	r := Collect(context.Background(), func(context.Context, ...string) ([]byte, error) {
		calls++
		return []byte("private-secret"), errors.New("private-secret")
	}, policy(), func() time.Time { return at })
	if calls != 1 || r.Failure != "query_failed" || strings.Contains(fmt.Sprint(r), "private-secret") {
		t.Fatal(r)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r = Collect(ctx, func(ctx context.Context, _ ...string) ([]byte, error) { return nil, ctx.Err() }, policy(), func() time.Time { return at })
	if r.Failure != "query_failed" {
		t.Fatal(r)
	}
	r = collect(t, policy(), []byte(strings.Repeat("x", MaxBytes+1)))
	if r.Failure != "output_limit" {
		t.Fatal(r)
	}
}
func TestCacheFreshnessFailureBindingAndRequiredFields(t *testing.T) {
	p := policy()
	r := collect(t, p, response(0, false, ""))
	c := Update(nil, p, r, at)
	if !c.Valid(p, at) || c.Due(p, at.Add(time.Minute)) {
		t.Fatal(c)
	}
	text, d := Notice(p, c, at)
	if !strings.Contains(text, "below_threshold") {
		t.Fatal(text)
	}
	c.Note(d, "primary", "example-conversation", false, true)
	r = collect(t, p, response(0, false, ""))
	c = Update(c, p, r, at.Add(15*time.Minute))
	_, d2 := Notice(p, c, at.Add(15*time.Minute))
	if d != d2 || c.WantsNotice(d2, "primary", "example-conversation", false) {
		t.Fatal("timestamp caused repeat")
	}
	c = Update(c, p, Report{Failure: "query_failed"}, at.Add(30*time.Minute))
	text, d2 = Notice(p, c, at.Add(30*time.Minute))
	if d == d2 || !strings.Contains(text, "status=unknown") || !strings.Contains(text, "historical") {
		t.Fatal(text)
	}
	text, _ = Notice(p, c, at.Add(2*time.Hour))
	if strings.Contains(text, "below_threshold") {
		t.Fatal(text)
	}
	changed := p
	changed.MaxOpen++
	if c.Valid(changed, at.Add(time.Hour)) {
		t.Fatal("wrong binding accepted")
	}
	if c.Valid(p, at.Add(-time.Minute)) {
		t.Fatal("future accepted")
	}
	good := Update(nil, p, r, at)
	b, _ := json.Marshal(good)
	for _, key := range []string{"version", "binding", "attemptedAt", "failure", "goodAt", "notice"} {
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		delete(m, key)
		damaged, _ := json.Marshal(m)
		var got Cache
		if json.Unmarshal(damaged, &got) != nil {
			t.Fatal("decode")
		}
		if got.Valid(p, at) {
			t.Fatalf("accepted missing %s", key)
		}
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	m["good"] = map[string]any{}
	damaged, _ := json.Marshal(m)
	var got Cache
	_ = json.Unmarshal(damaged, &got)
	if got.Valid(p, at) {
		t.Fatal("empty summary accepted as zero")
	}
}
func TestNoticeAttemptsAndTransitions(t *testing.T) {
	p := policy()
	c := Update(nil, p, Report{Failure: "query_failed"}, at)
	_, d := Notice(p, c, at)
	for i := 0; i < 3; i++ {
		if !c.WantsNotice(d, "primary", "example", false) {
			t.Fatal(i)
		}
		c.Note(d, "primary", "example", false, false)
	}
	if c.WantsNotice(d, "primary", "example", false) {
		t.Fatal("unbounded retries")
	}
	if !c.WantsNotice(d, "primary", "new-example", false) || !c.WantsNotice("changed", "primary", "example", false) {
		t.Fatal("transition suppressed")
	}
}

func TestInvalidCacheCannotBecomeAValidZeroOnRoundTrip(t *testing.T) {
	p := policy()
	c := Update(nil, p, Report{Complete: true, Summary: &Summary{}}, at)
	b, _ := json.Marshal(c)
	var fields map[string]any
	_ = json.Unmarshal(b, &fields)
	delete(fields, "failure")
	b, _ = json.Marshal(fields)
	var damaged Cache
	if err := json.Unmarshal(b, &damaged); err != nil {
		t.Fatal(err)
	}
	if damaged.Valid(p, at) {
		t.Fatal("damaged accepted")
	}
	b, _ = json.Marshal(damaged)
	var saved Cache
	if err := json.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Valid(p, at) {
		t.Fatal("unrelated save repaired damage into all-clear")
	}
	text, _ := Notice(p, &saved, at)
	if strings.Contains(text, "below_threshold") {
		t.Fatal(text)
	}
}

func TestLabelEvidenceRequiresNodesAndNames(t *testing.T) {
	cases := map[string]map[string]any{
		"missing-nodes": {"totalCount": 0},
		"null-nodes":    {"totalCount": 0, "nodes": nil},
		"null-element":  {"totalCount": 1, "nodes": []any{nil}},
		"missing-name":  {"totalCount": 1, "nodes": []any{map[string]any{}}},
		"empty-name":    {"totalCount": 1, "nodes": []any{map[string]any{"name": ""}}},
		"control-name":  {"totalCount": 1, "nodes": []any{map[string]any{"name": "line\nbreak"}}},
		"null-name":     {"totalCount": 1, "nodes": []any{map[string]any{"name": nil}}},
	}
	for name, labels := range cases {
		t.Run(name, func(t *testing.T) {
			v := pr(1)
			v["labels"] = labels
			p := policy()
			r := collect(t, p, countResponse(1), response(1, false, "", v))
			if r.Complete || r.Failure != "invalid_response" {
				t.Fatalf("malformed label evidence accepted: %+v", r)
			}
			text, _ := Notice(p, Update(nil, p, r, at), at)
			if !strings.Contains(text, "status=below_threshold") || !strings.Contains(text, "Details unavailable") {
				t.Fatal(text)
			}
		})
	}
}

func TestInventoryCompleteAtAcquisitionCap(t *testing.T) {
	pages := [][]byte{countResponse(MaxRows)}
	for page := 0; page < MaxRows/pageSize; page++ {
		rows := []map[string]any{}
		for i := 1; i <= pageSize; i++ {
			rows = append(rows, pr(page*pageSize+i))
		}
		pages = append(pages, response(MaxRows, page < MaxRows/pageSize-1, fmt.Sprintf("page-%d", page), rows...))
	}
	p := policy()
	p.MaxOpen = 5000
	r := collect(t, p, pages...)
	if !r.Complete || r.Summary == nil || r.Summary.Open != MaxRows || len(r.Rows) != MaxRows {
		t.Fatalf("%+v", r.Summary)
	}
	text, _ := Notice(p, Update(nil, p, r, at), at)
	if !strings.Contains(text, "below_threshold") {
		t.Fatal(text)
	}
}

func TestADeliveredNoticeIsNotRepeatedWhenItsConversationBecomesKnown(t *testing.T) {
	p := policy()
	_, d := Notice(p, Update(nil, p, Report{Failure: "query_failed"}, at), at)
	fresh := func(delivered bool) *Cache {
		c := Update(nil, p, Report{Failure: "query_failed"}, at)
		c.Note(d, "primary", "", false, delivered)
		return c
	}
	c := fresh(true)
	if !c.WantsNotice(d, "primary", "example", false) {
		t.Fatal("control: without adoption the notice is repeated")
	}
	c.AdoptConversation("primary", "example", false)
	if c.WantsNotice(d, "primary", "example", false) {
		t.Fatal("repeated in the conversation it was delivered to")
	}
	if !c.WantsNotice(d, "primary", "another", false) {
		t.Fatal("another conversation suppressed")
	}
	for name, c := range map[string]*Cache{"undelivered": fresh(false), "new conversation": fresh(true), "another target": fresh(true)} {
		switch name {
		case "new conversation":
			c.AdoptConversation("primary", "example", true)
		case "another target":
			c.AdoptConversation("fallback", "example", false)
		default:
			c.AdoptConversation("primary", "example", false)
		}
		if c.Notice.Conversation != "" {
			t.Fatalf("%s: adopted", name)
		}
	}
	var none *Cache
	none.AdoptConversation("primary", "example", false)
}

func TestCountOnlyCacheTransitions(t *testing.T) {
	p := policy()
	c := Update(nil, p, Report{Complete: true, Summary: &Summary{}}, at)
	c.Version = 1
	if !c.Valid(p, at) {
		t.Fatal("version 1 cache rejected")
	}
	now := at.Add(p.Interval)
	n := 300
	c = Update(c, p, Report{CountOnly: &n, Failure: "timeout"}, now)
	text, digest := Notice(p, c, now)
	if c.Version != 2 || c.Good == nil || !c.GoodAt.Equal(at) || strings.Contains(text, "0 draft") || !strings.Contains(text, "status=integration_first") {
		t.Fatal(text)
	}
	if c.Status(p, now.Add(p.MaxAge+time.Second)) != "unknown" {
		t.Fatal("expired count used")
	}
	n2 := 301
	c = Update(c, p, Report{CountOnly: &n2, Failure: "timeout"}, now.Add(p.Interval))
	if _, next := Notice(p, c, now.Add(p.Interval)); next == digest {
		t.Fatal("new count suppressed")
	}
	c = Update(c, p, Report{Failure: "timeout"}, now.Add(2*p.Interval))
	if c.CountOnly != nil || c.Status(p, now.Add(2*p.Interval)) != "unknown" {
		t.Fatal("failed count reused")
	}
}

func TestVersion1CacheWithoutCountOnlyLoads(t *testing.T) {
	p := policy()
	for _, tc := range []struct{ name, good, goodAt, failure, want string }{
		{"complete", `{"open":3,"draft":1,"held":0,"superseded":0,"blocked":0,"unknown":0,"branchDependencies":0,"oldest":"2026-01-02T11:00:00Z","additions":12,"deletions":3,"files":2}`, "2026-01-02T12:00:00Z", "", "integration_first"},
		{"failed", "null", "0001-01-01T00:00:00Z", "query_failed", "unknown"},
	} {
		raw := fmt.Sprintf(`{"version":1,"binding":%q,"attemptedAt":"2026-01-02T12:00:00Z","goodAt":%q,"good":%s,"failure":%q,"notice":null}`, p.Binding(), tc.goodAt, tc.good, tc.failure)
		var c Cache
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			t.Fatal(tc.name, err)
		}
		if !c.Valid(p, at) || c.CountOnly != nil || c.Due(p, at.Add(p.Interval-time.Second)) || c.Status(p, at) != tc.want {
			t.Fatalf("%s: %+v status=%s", tc.name, c, c.Status(p, at))
		}
	}
}
