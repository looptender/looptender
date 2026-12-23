package contextimport

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/cortexrecall"
	"github.com/looptender/looptender/internal/cortexrecords"
)

const src = "import:bb:3f9c2a1b@2030-01-04"

func note(fields string) []byte {
	return []byte("```cortex-record\n{\"schemaVersion\":1,\"scope\":\"project/example\",\"status\":\"active\",\"observedAt\":\"2030-01-04T00:00:00Z\"," + fields + "}\n```\n")
}

func decision(id, claim, words string) []byte {
	return note(fmt.Sprintf(`"id":%q,"kind":"person_decision","claim":%q,"provenance":{"kind":"recorded_person_statement","sourceRef":%q,"verbatimStatement":%q}`, id, claim, src, words))
}

func fact(id, claim string) []byte {
	return note(fmt.Sprintf(`"id":%q,"kind":"fact","claim":%q,"provenance":{"kind":"agent_claim","sourceRef":%q}`, id, claim, src))
}

func TestCheckTable(t *testing.T) {
	cases := []struct {
		name    string
		content []byte
		want    []string
	}{
		{"decision", decision("use-monorepo", "Keep the CLI and the site in one repository", "Use a monorepo"), nil},
		{"fact", fact("release-notes", "Release notes say what changed for a user"), nil},
		{"pointer", note(`"id":"export-design","kind":"work_artifact","claim":"Design for the billing export: docs/design/export.md","provenance":{"kind":"agent_claim","sourceRef":"` + src + `"}`), nil},
		{"obligation with trigger", note(`"id":"rerun-export","kind":"lane_obligation","claim":"Rerun the export test before release","fireOn":{"paths":["release/**"]},"provenance":{"kind":"agent_claim","sourceRef":"` + src + `"}`), nil},
		{"obligation without trigger", note(`"id":"rerun-export","kind":"lane_obligation","claim":"Rerun the export test before release","provenance":{"kind":"agent_claim","sourceRef":"` + src + `"}`), []string{ReasonNoTrigger}},
		{"control note", note(`"id":"hold","kind":"control_note","claim":"Hold the loop","provenance":{"kind":"agent_claim","sourceRef":"` + src + `"}`), []string{ReasonRefusedKind}},
		{"control reference", note(`"id":"ref","kind":"fact","claim":"A control reference","provenance":{"kind":"control_reference","sourceRef":"` + src + `"}`), []string{ReasonRefusedProvenance}},
		{"source not import", note(`"id":"x","kind":"fact","claim":"Some standing rule","provenance":{"kind":"agent_claim","sourceRef":"chat:1"}`), []string{ReasonSourceRef}},
		{"decision without words", note(`"id":"d","kind":"person_decision","claim":"A decision","provenance":{"kind":"agent_claim","sourceRef":"` + src + `"}`), []string{"record_missing_verbatim_statement"}},
		{"long words", decision("d", "A decision", strings.Repeat("w", MaxVerbatimBytes+1)), []string{ReasonVerbatimTooLong}},
		{"fake secret", fact("k", "The sandbox key is sk-exampleexampleexample0123"), []string{"secret_api_key"}},
		{"secret assignment", fact("k", "Use password: hunter2example for the sandbox"), []string{"secret_assignment"}},
		{"email", fact("e", "Send reports to someone@example.com"), []string{"personal_email"}},
		{"home path", fact("h", "The notes are in /Users/examplename/notes"), []string{"personal_home_path"}},
		{"phone", fact("p", "Call +1 555 010 0199 for access"), []string{"personal_phone"}},
		{"url credentials", fact("u", "Store at https://user:pw@example.com/db"), []string{"secret_url_credentials", "personal_email"}},
		{"two records", append(fact("a", "First rule here"), fact("b", "Second rule here")...), []string{ReasonNotOneRecord}},
		{"no record", []byte("# Just prose\n"), []string{ReasonNotOneRecord}},
		{"unclosed", []byte("```cortex-record\n{}\n"), []string{ReasonNotOneRecord}},
		{"malformed", []byte("```cortex-record\n{nope\n```\n"), []string{"record_malformed_json"}},
		{"unknown reference", note(`"id":"later","kind":"fact","claim":"A later rule","supersedes":["missing"],"provenance":{"kind":"agent_claim","sourceRef":"` + src + `"}`), []string{ReasonUnknownReference}},
		{"memory reference", note(`"id":"later","kind":"fact","claim":"A later rule","conflictsWith":["in-memory"],"provenance":{"kind":"agent_claim","sourceRef":"` + src + `"}`), nil},
		{"too large", fact("big", strings.Repeat("a ", MaxProposalBytes)), []string{ReasonTooLarge}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mem := []cortexrecall.File{{Path: "in-memory.md", Content: fact("in-memory", "A rule already in memory")}}
			res := Check(CheckInput{SourceRef: src, Proposals: []Proposal{{Name: "p.md", Content: c.content}}, Memory: mem, Records: []cortexrecords.MarkdownFile{{RelativePath: "in-memory.md", Content: mem[0].Content}}, MemoryIDs: map[string]bool{"in-memory": true}})
			f := res.Findings[0]
			if !reflect.DeepEqual(f.Reasons, c.want) {
				t.Fatalf("reasons %v, want %v", f.Reasons, c.want)
			}
			if (f.Status == StatusOK) != (len(c.want) == 0) {
				t.Fatalf("status %s", f.Status)
			}
		})
	}
}

func TestCheckReasonsNeverCarryText(t *testing.T) {
	res := Check(CheckInput{SourceRef: src, Proposals: []Proposal{{Name: "p.md", Content: fact("k", "token=SECRETVALUE12345 and someone@example.com")}}})
	for _, r := range res.Findings[0].Reasons {
		if strings.Contains(r, "SECRET") || strings.Contains(r, "example.com") {
			t.Fatalf("reason carries text: %q", r)
		}
	}
}

func TestCheckSupersessionAcrossProposals(t *testing.T) {
	early := decision("monorepo-early", "Keep two repositories", "two repos for now")
	late := note(`"id":"monorepo-late","kind":"person_decision","claim":"Keep one repository","supersedes":["monorepo-early"],"provenance":{"kind":"recorded_person_statement","sourceRef":"` + src + `","verbatimStatement":"actually one repo"}`)
	res := Check(CheckInput{SourceRef: src, Proposals: []Proposal{{Name: "b.md", Content: late}, {Name: "a.md", Content: early}}})
	if res.OK != 2 || res.Findings[1].Record.Supersedes[0] != "monorepo-early" {
		t.Fatalf("%+v", res)
	}
}

func TestCheckCaps(t *testing.T) {
	var props []Proposal
	for i := 0; i < MaxProposals+2; i++ {
		props = append(props, Proposal{Name: fmt.Sprintf("p%02d.md", i), Content: fact(fmt.Sprintf("r%02d", i), fmt.Sprintf("Standing rule number %d", i))})
	}
	res := Check(CheckInput{SourceRef: src, Proposals: props})
	if res.OK != MaxProposals || res.Rejected != 2 || res.Findings[MaxProposals].Reasons[0] != ReasonOverCount {
		t.Fatalf("ok %d rejected %d", res.OK, res.Rejected)
	}
	var big []Proposal
	for i := 0; i < 39; i++ {
		big = append(big, Proposal{Name: fmt.Sprintf("b%02d.md", i), Content: append([]byte(strings.Repeat("\n", 1500)), fact(fmt.Sprintf("b%02d", i), "A padded standing rule")...)})
	}
	res = Check(CheckInput{SourceRef: src, Proposals: big})
	if res.Bytes > MaxTotalBytes || res.OK == 0 || res.Rejected == 0 || res.Findings[len(big)-1].Reasons[0] != ReasonOverTotal {
		t.Fatalf("total cap: bytes %d rejected %d", res.Bytes, res.Rejected)
	}
}

func TestCheckRejectedBeforeAndOverlap(t *testing.T) {
	p := fact("rel", "Release notes say what changed for a user")
	res := Check(CheckInput{SourceRef: src, Proposals: []Proposal{{Name: "p.md", Content: p}}, Rejected: map[string]bool{Digest("fact", "Release notes say what changed for a user"): true}})
	if res.Findings[0].Reasons[0] != ReasonRejectedBefore {
		t.Fatalf("%v", res.Findings[0].Reasons)
	}
	mem := []cortexrecall.File{{Path: "release.md", Content: []byte("Release notes say what changed for a user, not which pull request did it.\n")}}
	res = Check(CheckInput{SourceRef: src, Proposals: []Proposal{{Name: "p.md", Content: p}}, Memory: mem})
	if len(res.Findings[0].Overlaps) != 1 || res.Findings[0].Overlaps[0].Path != "release.md" {
		t.Fatalf("overlaps %+v", res.Findings[0].Overlaps)
	}
}

func TestScanAllowsOrdinaryText(t *testing.T) {
	for _, s := range []string{
		"Observed 2030-01-04T00:00:00Z; version 1.2.3; issue #1097",
		"Design at docs/design/export.md and /Users/shared/fixtures",
		"Release on 2030-01-04, build 20300104",
	} {
		if got := Scan([]byte(s)); len(got) != 0 {
			t.Fatalf("%q matched %v", s, got)
		}
	}
}

func TestDecideRequest(t *testing.T) {
	ok := RequestFacts{Person: true, Conversation: true, MemoryDir: true}
	cases := []struct {
		name string
		mod  func(*RequestFacts)
		want error
	}{
		{"allowed", func(*RequestFacts) {}, nil},
		{"agent", func(f *RequestFacts) { f.Person = false }, ErrNotPerson},
		{"observed session", func(f *RequestFacts) { f.Conversation = false }, ErrNoConversation},
		{"no memory", func(f *RequestFacts) { f.MemoryDir = false }, ErrMemoryDirAbsent},
		{"pending", func(f *RequestFacts) { f.Pending = true }, ErrPending},
		{"daily cap", func(f *RequestFacts) { f.Recent = MaxRequestsPerDay }, ErrDailyCap},
		{"under cap", func(f *RequestFacts) { f.Recent = MaxRequestsPerDay - 1 }, nil},
		{"agent wins over cap", func(f *RequestFacts) { f.Person, f.Recent = false, 9 }, ErrNotPerson},
	}
	for _, c := range cases {
		f := ok
		c.mod(&f)
		if err := DecideRequest(f); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}

func TestRecentRequests(t *testing.T) {
	now := time.Date(2030, 1, 4, 12, 0, 0, 0, time.UTC)
	times := []time.Time{now.Add(-25 * time.Hour), now.Add(-23 * time.Hour), now.Add(-time.Minute), now.Add(time.Hour)}
	if n := RecentRequests(times, now); n != 2 {
		t.Fatalf("%d", n)
	}
	if got := TrimRequests(times, now); len(got) != 2 {
		t.Fatalf("%v", got)
	}
}

func TestDecideReview(t *testing.T) {
	now := time.Date(2030, 1, 4, 12, 0, 0, 0, time.UTC)
	check := CheckResult{Findings: []Finding{
		{Name: "a.md", Digest: "da", Status: StatusOK},
		{Name: "b.md", Digest: "db", Status: StatusOK},
		{Name: "c.md", Digest: "dc", Status: StatusRejected, Reasons: []string{"secret_api_key"}},
	}}
	empty := ReviewFile{}
	one := ReviewFile{Dispositions: []Disposition{{Name: "a.md", State: DispositionRejected}}}
	cases := []struct {
		name   string
		review ReviewFile
		req    ReviewRequest
		want   error
		n      int
	}{
		{"agent refused", empty, ReviewRequest{Action: ActionAccept, Name: "a.md"}, ErrReviewNotPerson, 0},
		{"accept", empty, ReviewRequest{Person: true, Action: ActionAccept, Name: "a.md"}, nil, 1},
		{"accept rejected by check", empty, ReviewRequest{Person: true, Action: ActionAccept, Name: "c.md"}, ErrNotAcceptable, 0},
		{"reject rejected by check", empty, ReviewRequest{Person: true, Action: ActionReject, Name: "c.md"}, nil, 1},
		{"unknown", empty, ReviewRequest{Person: true, Action: ActionAccept, Name: "z.md"}, ErrUnknownProposal, 0},
		{"twice", one, ReviewRequest{Person: true, Action: ActionAccept, Name: "a.md"}, ErrAlreadyDecided, 0},
		{"collision", empty, ReviewRequest{Person: true, Action: ActionAccept, Name: "a.md", Existing: map[string]bool{"a.md": true}}, ErrNoteNameCollision, 0},
		{"all before reading", empty, ReviewRequest{Person: true, Action: ActionAcceptRemaining}, ErrReadOneFirst, 0},
		{"all after one", one, ReviewRequest{Person: true, Action: ActionAcceptRemaining}, nil, 1},
		{"all agent", one, ReviewRequest{Action: ActionAcceptRemaining}, ErrReviewNotPerson, 0},
	}
	for _, c := range cases {
		c.req.Now = now
		if c.req.Action != ActionReject {
			if plan, err := PlanFor(check, c.review, c.req); err == nil {
				c.req.Want = PlanDigest(plan)
			}
		}
		ds, err := DecideReview(check, c.review, c.req)
		if !errors.Is(err, c.want) || len(ds) != c.n {
			t.Errorf("%s: %v %d, want %v %d", c.name, err, len(ds), c.want, c.n)
		}
	}
}

func TestStateOf(t *testing.T) {
	check := &CheckResult{Findings: []Finding{{Name: "a.md", Status: StatusOK}, {Name: "c.md", Status: StatusRejected}}}
	done := ReviewFile{Dispositions: []Disposition{{Name: "a.md", State: DispositionAccepted}}}
	cases := []struct {
		f    RunFacts
		want RunState
	}{
		{RunFacts{RequestOpen: true}, RunRequested},
		{RunFacts{RequestOpen: true, Delivered: true}, RunWriting},
		{RunFacts{RequestOpen: true, Delivered: true, WokenSince: true}, RunNotWritten},
		{RunFacts{RequestOpen: true, NotSent: true}, RunNotSent},
		{RunFacts{}, RunNotWritten},
		{RunFacts{Manifest: true}, RunToReview},
		{RunFacts{Manifest: true, Check: check}, RunToReview},
		{RunFacts{Manifest: true, Check: check, Review: done}, RunReviewed},
	}
	for i, c := range cases {
		if got := StateOf(c.f); got != c.want {
			t.Errorf("%d: %s, want %s", i, got, c.want)
		}
	}
	if !Pending(RunRequested) || !Pending(RunWriting) || !Pending(RunToReview) || Pending(RunNotWritten) || Pending(RunNotSent) || Pending(RunReviewed) {
		t.Fatal("pending")
	}
}

func TestGuideAndSourceRef(t *testing.T) {
	at := time.Date(2030, 1, 4, 9, 0, 0, 0, time.UTC)
	ref := SourceRef("claude-code", "3f9c2a1b", at)
	if ref != "import:claude-code:3f9c2a1b@2030-01-04" {
		t.Fatal(ref)
	}
	g := Guide("/tmp/example/.proposals/import/20300104T090000Z", ref, "project/example")
	for _, want := range []string{"/tmp/example/.proposals/import/20300104T090000Z", ref, "Do not open transcript files", "fireOn", "looptender cortex import done", "--compacted", "control_note"} {
		if !strings.Contains(g, want) {
			t.Fatalf("guide lacks %q", want)
		}
	}
	if !ValidRunID(RunID(at)) || ValidRunID("../x") {
		t.Fatal("run id")
	}
}
