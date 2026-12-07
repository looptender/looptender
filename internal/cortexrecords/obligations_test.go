package cortexrecords

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func obl(id, kind, scope, status, observedAt, claim, extra string) string {
	prov := `{"kind":"agent_claim","sourceRef":"example-handoff"}`
	if kind == "person_decision" {
		prov = `{"kind":"recorded_person_statement","sourceRef":"example-chat","recordedBy":"example-coordinator","verbatimStatement":"Fictional owner words."}`
	}
	return "```cortex-record\n" + `{"schemaVersion":1,"id":"` + id + `","kind":"` + kind + `","scope":"` + scope +
		`","claim":"` + claim + `","status":"` + status + `","observedAt":"` + observedAt + `","provenance":` + prov + extra + "}\n```\n\n"
}

const reconcileCue = `,"fireOn":{"wake":true,"paths":["internal/invoice/rounding*.go","internal/invoice/**/testdata/**"],"commands":["gh pr create","git tag"]}`

func invoiceMemory(extra ...string) []MarkdownFile {
	body := "# Fictional invoices\n\n" +
		obl("example-run-reconcile", "lane_obligation", "example/invoices", "active", "2030-01-02T00:00:00Z",
			"Before changing invoice rounding, run the reconciliation fixture and record its result.", reconcileCue) +
		obl("example-older-ack", "lane_obligation", "example/ops", "active", "2030-01-01T00:00:00Z",
			"At each wake, post the fictional ops acknowledgement.", `,"fireOn":{"wake":true}`) +
		obl("example-fact", "fact", "example/invoices", "active", "2030-01-01T00:00:00Z", "Rounding is half-even.", "") +
		strings.Join(extra, "")
	return []MarkdownFile{{"work.md", []byte(body)}}
}

func TestFireOnAcceptedOnV1AndV2AndRoundTrips(t *testing.T) {
	r, err := Evaluate(invoiceMemory())
	if err != nil {
		t.Fatal(err)
	}
	want := &FireOn{Wake: true, Paths: []string{"internal/invoice/rounding*.go", "internal/invoice/**/testdata/**"}, Commands: []string{"gh pr create", "git tag"}}
	if !reflect.DeepEqual(r.Records[0].FireOn, want) {
		t.Fatalf("fireOn = %+v", r.Records[0].FireOn)
	}
	if r.Records[2].FireOn != nil {
		t.Fatal("a record without fireOn gained one")
	}
	block, err := appendRecordBlock(nil, r.Records[0].Record)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Evaluate([]MarkdownFile{{"again.md", block}})
	if err != nil || !reflect.DeepEqual(again.Records[0].FireOn, want) {
		t.Fatalf("round trip: %v %+v", err, again.Records)
	}
}

func TestFireOnRefusals(t *testing.T) {
	cases := map[string]struct {
		kind, extra string
		code        RefusalCode
	}{
		"on a fact":             {"fact", `,"fireOn":{"wake":true}`, RefusalInvalidField},
		"on a work artifact":    {"work_artifact", `,"fireOn":{"paths":["a.go"]}`, RefusalInvalidField},
		"no entry":              {"lane_obligation", `,"fireOn":{}`, RefusalInvalidField},
		"wake false only":       {"lane_obligation", `,"fireOn":{"wake":false}`, RefusalInvalidField},
		"empty paths":           {"lane_obligation", `,"fireOn":{"wake":true,"paths":[]}`, RefusalInvalidField},
		"wake not bool":         {"lane_obligation", `,"fireOn":{"wake":"yes"}`, RefusalInvalidField},
		"not an object":         {"lane_obligation", `,"fireOn":true`, RefusalInvalidField},
		"unknown key":           {"lane_obligation", `,"fireOn":{"wake":true,"files":["a"]}`, RefusalUnknownField},
		"absolute path":         {"lane_obligation", `,"fireOn":{"paths":["/etc/passwd"]}`, RefusalInvalidField},
		"dot-dot path":          {"lane_obligation", `,"fireOn":{"paths":["a/../b"]}`, RefusalInvalidField},
		"partial double star":   {"lane_obligation", `,"fireOn":{"paths":["a/b**"]}`, RefusalInvalidField},
		"empty segment":         {"lane_obligation", `,"fireOn":{"paths":["a//b"]}`, RefusalInvalidField},
		"duplicate path":        {"lane_obligation", `,"fireOn":{"paths":["a.go","a.go"]}`, RefusalInvalidField},
		"double-spaced command": {"lane_obligation", `,"fireOn":{"commands":["git  tag"]}`, RefusalInvalidField},
		"padded command":        {"lane_obligation", `,"fireOn":{"commands":[" git tag"]}`, RefusalInvalidField},
		"duplicate fireOn key":  {"lane_obligation", `,"fireOn":{"wake":true},"fireOn":{"wake":true}`, RefusalDuplicateKey},
		"notBefore only":        {"lane_obligation", `,"fireOn":{"notBefore":"2030-01-11T00:00:00Z"}`, RefusalInvalidField},
		"notBefore a date":      {"lane_obligation", `,"fireOn":{"wake":true,"notBefore":"2030-01-11"}`, RefusalInvalidField},
		"notBefore a number":    {"lane_obligation", `,"fireOn":{"wake":true,"notBefore":20300111}`, RefusalInvalidField},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := []MarkdownFile{{"m.md", []byte(obl("example-x", c.kind, "example/a", "active", "2030-01-01T00:00:00Z", "Fictional claim.", c.extra))}}
			_, err := Evaluate(f)
			var r *RefusalError
			if !errors.As(err, &r) || r.Code != c.code {
				t.Fatalf("got %v, want %s", err, c.code)
			}
		})
	}
	var cmds []string
	for i := 0; i < 17; i++ {
		cmds = append(cmds, `"cmd`+string(rune('a'+i))+`"`)
	}
	f := []MarkdownFile{{"m.md", []byte(obl("example-x", "lane_obligation", "example/a", "active", "2030-01-01T00:00:00Z", "C.", `,"fireOn":{"commands":[`+strings.Join(cmds, ",")+`]}`))}}
	if _, err := Evaluate(f); err == nil {
		t.Fatal("17 distinct commands accepted")
	}
	cmds = cmds[:16]
	f = []MarkdownFile{{"m.md", []byte(obl("example-x", "lane_obligation", "example/a", "active", "2030-01-01T00:00:00Z", "C.", `,"fireOn":{"commands":[`+strings.Join(cmds, ",")+`]}`))}}
	if _, err := Evaluate(f); err != nil {
		t.Fatalf("16 commands refused: %v", err)
	}
}

func TestObligationWithoutCueWarnsAndDoesNotRefuse(t *testing.T) {
	f := invoiceMemory(
		obl("example-bare", "lane_obligation", "example/invoices", "active", "2030-01-03T00:00:00Z", "Remember the thing.", ""),
		obl("example-applies", "lane_obligation", "example/ops", "active", "2030-01-03T00:00:00Z", "Run the ack before closing invoices.", `,"appliesTo":["example/invoices"]`),
		obl("example-review", "lane_obligation", "example/invoices", "needs_review", "2030-01-03T00:00:00Z", "A person must look.", ""),
		obl("example-done", "lane_obligation", "example/invoices", "resolved", "2030-01-03T00:00:00Z", "Done.", ""),
		obl("example-decision", "person_decision", "example/invoices", "active", "2030-01-03T00:00:00Z", "Owner chose half-even.", ""),
	)
	r, err := Evaluate(f)
	if err != nil {
		t.Fatalf("a missing cue refused the set: %v", err)
	}
	if want := []Warning{{WarnObligationWithoutCue, "example-bare"}}; !reflect.DeepEqual(r.Warnings, want) {
		t.Fatalf("warnings = %+v", r.Warnings)
	}
	if r.Summary.WarningCounts[WarnObligationWithoutCue] != 1 {
		t.Fatalf("summary counts = %+v", r.Summary.WarningCounts)
	}
	clean, _ := Evaluate(invoiceMemory())
	if clean.Warnings != nil || clean.Summary.WarningCounts != nil {
		t.Fatal("a set with every obligation cued carries warnings")
	}
}

func dueIDs(t *testing.T, f []MarkdownFile, req DueRequest) []string {
	t.Helper()
	r, err := Due(f, req)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, it := range r.Items {
		ids = append(ids, it.ID+" | "+it.Matched)
	}
	return ids
}

func TestDueMatchesEachCueAndNothingElse(t *testing.T) {
	f := invoiceMemory(
		obl("example-done", "lane_obligation", "example/invoices", "active", "2029-12-01T00:00:00Z", "Old obligation, superseded.", `,"fireOn":{"wake":true,"paths":["**"]}`),
		obl("example-done-resolved", "lane_obligation", "example/invoices", "resolved", "2030-01-05T00:00:00Z", "Ran it.", `,"supersedes":["example-done"]`),
		obl("example-closed", "lane_obligation", "example/invoices", "resolved", "2029-12-01T00:00:00Z", "Closed obligation.", `,"fireOn":{"wake":true,"commands":["git"]}`),
	)
	cases := []struct {
		name string
		req  DueRequest
		want []string
	}{
		{"wake, oldest first", DueRequest{Wake: true}, []string{"example-older-ack | wake", "example-run-reconcile | wake"}},
		{"wake in one scope", DueRequest{Wake: true, Scopes: []string{"example/invoices"}}, []string{"example-run-reconcile | wake"}},
		{"path star", DueRequest{Path: "internal/invoice/rounding_mode.go"}, []string{"example-run-reconcile | path internal/invoice/rounding*.go"}},
		{"path dot slash", DueRequest{Path: "./internal/invoice/rounding.go"}, []string{"example-run-reconcile | path internal/invoice/rounding*.go"}},
		{"path double star", DueRequest{Path: "internal/invoice/tax/eu/testdata/case.json"}, []string{"example-run-reconcile | path internal/invoice/**/testdata/**"}},
		{"path double star zero segments", DueRequest{Path: "internal/invoice/testdata/a"}, []string{"example-run-reconcile | path internal/invoice/**/testdata/**"}},
		{"near-miss path", DueRequest{Path: "internal/invoice/round.go"}, []string{}},
		{"star does not cross a slash", DueRequest{Path: "internal/invoice/rounding/x.go"}, []string{}},
		{"command prefix", DueRequest{Command: "git tag v1.2.0"}, []string{"example-run-reconcile | command git tag"}},
		{"command extra spaces", DueRequest{Command: "  gh   pr create --fill"}, []string{"example-run-reconcile | command gh pr create"}},
		{"near-miss command token", DueRequest{Command: "git tagx v1"}, []string{}},
		{"shorter command", DueRequest{Command: "git"}, []string{}},
		{"unknown scope", DueRequest{Wake: true, Scopes: []string{"example/none"}}, []string{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := dueIDs(t, f, c.req); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestDueScopeUsesAppliesTo(t *testing.T) {
	f := invoiceMemory(obl("example-cross", "lane_obligation", "example/ops", "active", "2030-01-03T00:00:00Z", "Run the ops ack.", `,"appliesTo":["example/*"],"fireOn":{"wake":true}`))
	got := dueIDs(t, f, DueRequest{Wake: true, Scopes: []string{"example/invoices"}})
	if want := []string{"example-run-reconcile | wake", "example-cross | wake"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestDueRefusals(t *testing.T) {
	for name, req := range map[string]DueRequest{
		"no cue":        {},
		"two cues":      {Wake: true, Path: "a.go"},
		"absolute path": {Path: "/a.go"},
		"escaping path": {Path: "../a.go"},
		"blank command": {Command: "   "},
		"bad scope":     {Wake: true, Scopes: []string{"bad scope"}},
	} {
		if _, err := Due(invoiceMemory(), req); err == nil || err.(*RefusalError).Code != RefusalInvalidCue {
			t.Fatalf("%s: %v", name, err)
		}
	}
	bad := append(invoiceMemory(), MarkdownFile{"bad.md", []byte(obl("example-bad", "fact", "example/a", "active", "2030-01-01T00:00:00Z", "C.", `,"fireOn":{"wake":true}`))})
	if r, err := Due(bad, DueRequest{Wake: true}); err == nil || len(r.Items) != 0 {
		t.Fatalf("invalid set fired: %+v %v", r, err)
	}
}

func TestDueLeavesOutDeferredAndCountsThem(t *testing.T) {
	r, err := Due(invoiceMemory(), DueRequest{Wake: true, Deferred: map[string]bool{"example-older-ack": true}})
	if err != nil || len(r.Items) != 1 || r.Items[0].ID != "example-run-reconcile" || r.DeferredHidden != 1 {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestDueHoldsNotBeforeUntilItsTimeWithoutSpendingDeferrals(t *testing.T) {
	gated := obl("example-retire-later", "lane_obligation", "example/ops", "active", "2030-01-03T00:00:00Z",
		"At the first wake on or after 2030-01-11, retire the fictional example lane.", `,"fireOn":{"wake":true,"notBefore":"2030-01-11T09:00:00+01:00"}`)
	files := invoiceMemory(gated)
	ev, err := Evaluate(files)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2030, 1, 11, 8, 0, 0, 0, time.UTC)
	if nb := ev.Records[3].FireOn.NotBefore; nb == nil || !nb.Equal(want) || nb.Location() != time.UTC {
		t.Fatalf("notBefore = %v", nb)
	}
	cases := []struct {
		name      string
		now       time.Time
		listed    bool
		notYetDue int
	}{
		{"a day before", want.Add(-24 * time.Hour), false, 1},
		{"one nanosecond before", want.Add(-time.Nanosecond), false, 1},
		{"no time given", time.Time{}, false, 1},
		{"exactly at", want, true, 0},
		{"after", want.Add(time.Hour), true, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, err := Due(files, DueRequest{Wake: true, Now: c.now})
			if err != nil {
				t.Fatal(err)
			}
			listed := false
			for _, it := range r.Items {
				listed = listed || it.ID == "example-retire-later"
			}
			if listed != c.listed || r.NotYetDue != c.notYetDue || r.DeferredHidden != 0 || len(r.Items) != 2+map[bool]int{true: 1}[c.listed] {
				t.Fatalf("%+v", r)
			}
		})
	}
	r, err := Due(files, DueRequest{Wake: true, Now: want.Add(-time.Hour), Deferred: map[string]bool{"example-retire-later": true}})
	if err != nil || r.NotYetDue != 1 || r.DeferredHidden != 0 {
		t.Fatalf("a not-yet-due obligation counted as deferred: %+v %v", r, err)
	}
	block, err := appendRecordBlock(nil, ev.Records[3].Record)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Evaluate([]MarkdownFile{{"again.md", block}})
	if err != nil || again.Records[0].FireOn.NotBefore == nil || !again.Records[0].FireOn.NotBefore.Equal(want) {
		t.Fatalf("round trip: %v %+v", err, again.Records)
	}
}

var resolveNow = time.Date(2030, 1, 10, 12, 0, 0, 0, time.UTC)

func TestResolveAppendsSuccessorAndStopsFiring(t *testing.T) {
	f := invoiceMemory()
	res, err := ResolveObligation(f, ResolveRequest{ID: "example-run-reconcile", Status: StatusResolved, Evidence: EvidenceTestRun, Ref: "example-run-42", Note: "Reconciliation fixture passed after the change.", Now: resolveNow})
	if err != nil {
		t.Fatal(err)
	}
	if res.Target != 0 || !strings.HasPrefix(string(res.Content), string(f[0].Content)) {
		t.Fatal("the original content was not kept as a prefix")
	}
	s := res.Successor
	if s.ID != "example-run-reconcile-resolved" || s.Scope != "example/invoices" || s.Kind != KindLaneObligation || s.Status != StatusResolved ||
		!reflect.DeepEqual(s.Supersedes, []string{"example-run-reconcile"}) || s.Provenance.Kind != ProvenanceAgentClaim ||
		s.Verification == nil || s.Verification.Kind != EvidenceTestRun || !s.ObservedAt.Equal(resolveNow) || s.FireOn != nil {
		t.Fatalf("successor = %+v", s)
	}
	next := []MarkdownFile{{f[0].RelativePath, res.Content}}
	if got := dueIDs(t, next, DueRequest{Path: "internal/invoice/rounding.go"}); len(got) != 0 {
		t.Fatalf("resolved obligation still fires: %q", got)
	}
	ev, _ := Evaluate(next)
	for _, rec := range ev.Records {
		if rec.ID == s.ID && !reflect.DeepEqual(rec.ReviewReasons, []ReviewReason{ReviewUnverifiedCompletion}) {
			t.Fatalf("resolution is not marked unverified: %+v", rec.ReviewReasons)
		}
	}
	if _, err := ResolveObligation(next, ResolveRequest{ID: "example-run-reconcile", Status: StatusResolved, Ref: "r", Note: "n", Now: resolveNow}); err == nil || err.(*RefusalError).Code != RefusalObligationNotOpen {
		t.Fatalf("second resolve: %v", err)
	}
}

func TestResolveEscalateStopsFiringAndStaysOpenForAPerson(t *testing.T) {
	res, err := ResolveObligation(invoiceMemory(), ResolveRequest{ID: "example-older-ack", Status: StatusNeedsReview, Ref: "example-ref", Note: "The ack channel is gone; a person must decide.", Now: resolveNow})
	if err != nil || res.Successor.ID != "example-older-ack-escalated" {
		t.Fatalf("%+v %v", res.Successor, err)
	}
	next := []MarkdownFile{{"work.md", res.Content}}
	if got := dueIDs(t, next, DueRequest{Wake: true}); !reflect.DeepEqual(got, []string{"example-run-reconcile | wake"}) {
		t.Fatalf("got %q", got)
	}
	ev, _ := Evaluate(next)
	if !strings.Contains(strings.Join(ev.ReviewNeedIDs, ","), "example-older-ack-escalated") {
		t.Fatalf("escalation not listed for review: %v", ev.ReviewNeedIDs)
	}
}

func TestResolveRefusals(t *testing.T) {
	decision := obl("example-decision", "person_decision", "example/invoices", "active", "2030-01-03T00:00:00Z", "Owner must choose the rounding mode.", `,"fireOn":{"wake":true}`)
	f := invoiceMemory(decision, obl("example-run-reconcile-resolved", "fact", "example/invoices", "active", "2030-01-03T00:00:00Z", "Taken ID.", ""))
	base := ResolveRequest{Status: StatusResolved, Ref: "example-ref", Note: "Done.", Now: resolveNow}
	cases := []struct {
		name string
		mod  func(*ResolveRequest)
		code RefusalCode
	}{
		{"unknown", func(r *ResolveRequest) { r.ID = "example-missing" }, RefusalUnknownObligation},
		{"not an obligation", func(r *ResolveRequest) { r.ID = "example-fact" }, RefusalObligationNotOpen},
		{"person decision without words", func(r *ResolveRequest) { r.ID = "example-decision" }, RefusalPersonStatement},
		{"default successor ID taken", func(r *ResolveRequest) { r.ID = "example-run-reconcile" }, RefusalSuccessorID},
		{"bad status", func(r *ResolveRequest) { r.ID = "example-older-ack"; r.Status = StatusActive }, RefusalInvalidResolution},
		{"empty note", func(r *ResolveRequest) { r.ID = "example-older-ack"; r.Note = "" }, RefusalInvalidResolution},
		{"missing ref", func(r *ResolveRequest) { r.ID = "example-older-ack"; r.Ref = "" }, RefusalInvalidResolution},
		{"person words on a lane obligation", func(r *ResolveRequest) { r.ID = "example-older-ack"; r.PersonStatement = "x"; r.RecordedBy = "y" }, RefusalInvalidResolution},
		{"bad evidence", func(r *ResolveRequest) { r.ID = "example-older-ack"; r.Evidence = "vibes" }, RefusalInvalidResolution},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := base
			c.mod(&req)
			_, err := ResolveObligation(f, req)
			var r *RefusalError
			if !errors.As(err, &r) || r.Code != c.code {
				t.Fatalf("got %v, want %s", err, c.code)
			}
		})
	}
	req := base
	req.ID, req.NewID, req.PersonStatement, req.RecordedBy = "example-decision", "example-decision-answer", "Use half-even.", "example-coordinator"
	res, err := ResolveObligation(f, req)
	if err != nil || res.Successor.Provenance.Kind != ProvenanceRecordedPersonStatement || res.Successor.Provenance.VerbatimStatement != "Use half-even." {
		t.Fatalf("%+v %v", res.Successor, err)
	}
}

func TestDeferralLimitAndInForce(t *testing.T) {
	now := time.Date(2030, 1, 10, 12, 0, 0, 0, time.UTC)
	var file []byte
	for i := 0; i < MaxDeferralsInARow; i++ {
		ds, err := ParseDeferrals(file)
		if err != nil {
			t.Fatal(err)
		}
		line, err := NewDeferral(ds, "example-run-reconcile", UntilNextWake, "Waiting for the fixture data.", now.Add(time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatalf("deferral %d: %v", i+1, err)
		}
		file = append(file, line...)
	}
	ds, err := ParseDeferrals(file)
	if err != nil || len(ds) != 2 {
		t.Fatal(err)
	}
	if _, err := NewDeferral(ds, "example-run-reconcile", UntilNextWake, "Again.", now); err == nil || err.(*RefusalError).Code != RefusalDeferLimit {
		t.Fatalf("third deferral: %v", err)
	}
	if _, err := NewDeferral(ds, "example-older-ack", UntilNextWake, "Other obligation.", now); err != nil {
		t.Fatalf("another obligation was limited: %v", err)
	}
	for name, until := range map[string]string{"past": "2030-01-10T11:00:00Z", "too far": "2030-03-01T00:00:00Z", "garbage": "tomorrow"} {
		if _, err := NewDeferral(nil, "example-x", until, "r", now); err == nil || err.(*RefusalError).Code != RefusalInvalidUntil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := NewDeferral(nil, "example-x", UntilNextWake, "two\nlines", now); err == nil || err.(*RefusalError).Code != RefusalInvalidReason {
		t.Fatalf("multi-line reason: %v", err)
	}

	if !DeferredIDs(ds, now, now.Add(-time.Hour))["example-run-reconcile"] {
		t.Fatal("next_wake deferral not in force before the next wake")
	}
	if DeferredIDs(ds, now, now.Add(time.Hour))["example-run-reconcile"] {
		t.Fatal("next_wake deferral still in force after a later wake")
	}
	if DeferredIDs(ds, now, time.Time{})["example-run-reconcile"] {
		t.Fatal("unknown last wake hid the obligation")
	}
	line, _ := NewDeferral(nil, "example-x", "2030-01-11T00:00:00Z", "Until tomorrow.", now)
	timed, _ := ParseDeferrals(line)
	if !DeferredIDs(timed, now, time.Time{})["example-x"] || DeferredIDs(timed, now.Add(24*time.Hour), time.Time{})["example-x"] {
		t.Fatal("timed deferral in force at the wrong times")
	}
}

func TestParseDeferralsIsStrict(t *testing.T) {
	for name, data := range map[string]string{
		"unknown field": `{"v":1,"id":"example-x","at":"2030-01-01T00:00:00Z","until":"next_wake","reason":"r","extra":1}`,
		"wrong version": `{"v":2,"id":"example-x","at":"2030-01-01T00:00:00Z","until":"next_wake","reason":"r"}`,
		"bad until":     `{"v":1,"id":"example-x","at":"2030-01-01T00:00:00Z","until":"later","reason":"r"}`,
		"not json":      `defer it`,
	} {
		if _, err := ParseDeferrals([]byte(data + "\n")); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	if _, err := ParseDeferrals(make([]byte, MaxDeferralFileBytes+1)); err == nil || err.(*RefusalError).Code != RefusalDeferralFileSize {
		t.Fatalf("oversize: %v", err)
	}
}

func TestMatchPathDoubleStarIsLinear(t *testing.T) {
	pattern := strings.Repeat("**/a/", 12) + "b"
	if !validPathPattern(pattern) {
		t.Fatal("adversarial pattern no longer valid; update the probe")
	}
	segs := make([]string, 60)
	for i := range segs {
		segs[i] = "a"
	}
	p := strings.Join(segs, "/")
	done := make(chan bool, 1)
	go func() { done <- matchPath(pattern, p) || !matchPath(pattern, p+"/b") }()
	select {
	case bad := <-done:
		if bad {
			t.Fatal("adversarial pair matched wrongly")
		}
	case <-time.After(time.Second):
		t.Fatal("matchPath backtracks on **")
	}
	for _, c := range []struct {
		pat, path string
		want      bool
	}{
		{"**", "a/b", true}, {"**", "a", true}, {"a/**", "a", true}, {"**/b", "b", true},
		{"a/**/b", "a/x/y/b", true}, {"a/**/b", "a/b", true}, {"a/**/b", "a/x/c", false},
		{"a*c/**", "abbc/d", true}, {"a*c", "ab/c", false},
	} {
		if got := matchPath(c.pat, c.path); got != c.want {
			t.Fatalf("matchPath(%q, %q) = %v", c.pat, c.path, got)
		}
	}
}

func TestNextWakeDeferralWithinTheSameSecondAsTheWake(t *testing.T) {
	wake := time.Date(2030, 1, 10, 12, 0, 0, 400e6, time.UTC)
	after, _ := NewDeferral(nil, "example-x", UntilNextWake, "r", wake.Add(300*time.Millisecond))
	ds, err := ParseDeferrals(after)
	if err != nil {
		t.Fatal(err)
	}
	if !DeferredIDs(ds, wake.Add(time.Second), wake)["example-x"] {
		t.Fatal("deferral written after the wake in the same second is not in force")
	}
	before, _ := NewDeferral(nil, "example-x", UntilNextWake, "r", wake.Add(-200*time.Millisecond))
	ds, _ = ParseDeferrals(before)
	if DeferredIDs(ds, wake.Add(time.Second), wake)["example-x"] {
		t.Fatal("deferral written before the wake is still in force")
	}
}
