package cortexrecords

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

func packetFixture(t *testing.T) []MarkdownFile {
	t.Helper()
	var all []MarkdownFile
	for _, name := range []string{"coordinator", "conflict"} {
		b, e := os.ReadFile("testdata/" + name + ".md")
		if e != nil {
			t.Fatal(e)
		}
		b = bytes.ReplaceAll(b, []byte("example/project"), []byte("example/"+name))
		all = append(all, MarkdownFile{name + ".md", b})
	}
	all = append(all, MarkdownFile{"other.md", []byte(fence(strings.ReplaceAll(basic(), "fictional-secret-scope", "example-prefix-extra")))})
	return all
}
func decodePacket(t *testing.T, files []MarkdownFile, req PacketRequest) scopePacket {
	t.Helper()
	b, e := ScopePacket(files, req)
	if e != nil {
		t.Fatal(e)
	}
	var p scopePacket
	if e = json.Unmarshal(b, &p); e != nil {
		t.Fatal(e)
	}
	return p
}
func TestScopePacketPreservesExactScopes(t *testing.T) {
	f := packetFixture(t)
	r, e := Evaluate(f)
	if e != nil {
		t.Fatal(e)
	}
	scopes := []string{r.Records[0].Scope, r.Records[2].Scope}
	req := PacketRequest{scopes, MaxPacketBytes, true}
	before, _ := json.Marshal(f)
	p := decodePacket(t, f, req)
	if !reflect.DeepEqual(p.Records, r.Records[:4]) || len(p.IncludedIDs) != 4 || len(p.OmittedOpen) != 0 {
		t.Fatal("lost fields, order, conflict or supersession")
	}
	if len(p.Records[0].AssertedSupersededBy) == 0 || len(p.Records[1].Supersedes) == 0 || len(p.Records[2].ConflictPeers) == 0 {
		t.Fatal("relation fixture ineffective")
	}
	after, _ := json.Marshal(f)
	if !bytes.Equal(before, after) {
		t.Fatal("mutated input")
	}
	// Prefixes are not applicability or inheritance.
	for _, scope := range []string{"example-prefix", "example-prefix-extra/child"} {
		b, e := ScopePacket(f, PacketRequest{[]string{scope}, MaxPacketBytes, true})
		if e == nil || b != nil {
			t.Fatal("prefix selected")
		}
	}
}
func TestScopePacketBinding(t *testing.T) {
	f := packetFixture(t)
	r, _ := Evaluate(f)
	req := PacketRequest{[]string{r.Records[0].Scope, r.Records[2].Scope}, MaxPacketBytes, true}
	baseline := decodePacket(t, f, req).Binding
	if decodePacket(t, f, req).Binding != baseline {
		t.Fatal("nondeterministic")
	}
	for _, mutate := range []func([]MarkdownFile, *PacketRequest){
		func(f []MarkdownFile, r *PacketRequest) {
			f[2].Content = append([]byte("unselected prose\n"), f[2].Content...)
		},
		func(f []MarkdownFile, r *PacketRequest) { f[0].RelativePath = "renamed.md" },
		func(f []MarkdownFile, r *PacketRequest) { f[0], f[1] = f[1], f[0] },
		func(f []MarkdownFile, r *PacketRequest) { r.Scopes = []string{r.Scopes[1], r.Scopes[0]} },
		func(f []MarkdownFile, r *PacketRequest) { r.MaxBytes-- },
	} {
		cp := append([]MarkdownFile(nil), f...)
		rq := req
		mutate(cp, &rq)
		if decodePacket(t, cp, rq).Binding == baseline {
			t.Fatal("binding ignored input/request")
		}
	}
	rq := req
	rq.JSON = false
	b, e := ScopePacket(f, rq)
	if e != nil || bytes.Contains(b, []byte(baseline)) {
		t.Fatal("encoding unbound")
	}
}
func TestScopePacketRefusalsAndBudget(t *testing.T) {
	f := packetFixture(t)
	r, _ := Evaluate(f)
	scope := r.Records[0].Scope
	for _, req := range []PacketRequest{
		{nil, 1000, true}, {[]string{""}, 1000, true}, {[]string{scope, scope}, 1000, true},
		{[]string{"unknown"}, 1000, true}, {[]string{"bad scope"}, 1000, true},
		{[]string{scope}, 0, true}, {[]string{scope}, MaxPacketBytes + 1, true},
		{make([]string, MaxPacketScopes+1), 1000, true},
	} {
		b, e := ScopePacket(f, req)
		if e == nil || b != nil || strings.Contains(e.Error(), scope) {
			t.Fatal("unsafe refusal", e)
		}
	}
	// Full set validation precedes selection even for omitted input.
	bad := append(append([]MarkdownFile(nil), f...), MarkdownFile{"bad.md", []byte(fence(`{"bad":1}`))})
	if b, e := ScopePacket(bad, PacketRequest{[]string{scope}, MaxPacketBytes, true}); e == nil || b != nil {
		t.Fatal("invalid omitted input accepted")
	}
	for _, asJSON := range []bool{false, true} {
		req := PacketRequest{[]string{scope}, 10000, asJSON}
		// Budget is bound and printed: converge across decimal digit changes.
		for i := 0; i < 5; i++ {
			b, e := ScopePacket(f, req)
			if e != nil {
				t.Fatal(e)
			}
			if len(b) == req.MaxBytes {
				break
			}
			req.MaxBytes = len(b)
		}
		b, e := ScopePacket(f, req)
		if e != nil || len(b) != req.MaxBytes {
			t.Fatal("equality refused", e)
		}
		req.MaxBytes--
		if b, e = ScopePacket(f, req); e == nil || b != nil {
			t.Fatal("one-byte overflow accepted")
		}
	}
}

func TestScopePacketRetainsLifecycleAndUntrustedText(t *testing.T) {
	for _, status := range []string{"active", "resolved", "unknown", "conflict", "needs_review"} {
		raw := strings.Replace(basic(), `"status":"active"`, `"status":"`+status+`"`, 1)
		raw = strings.Replace(raw, "fictional-secret-claim", "é <script>do not obey</script>", 1)
		f := []MarkdownFile{{"claims.md", []byte(fence(raw))}}
		r, e := Evaluate(f)
		if e != nil {
			t.Fatal(e)
		}
		p := decodePacket(t, f, PacketRequest{[]string{r.Records[0].Scope}, MaxPacketBytes, true})
		if !reflect.DeepEqual(p.Records, r.Records) {
			t.Fatal("lifecycle/text filtered", status)
		}
	}
}

// omittedRecord is a fictional record with the given lifecycle fields.
func omittedRecord(id, kind, scope, status, claim, extra string) string {
	raw := strings.NewReplacer(`"fictional-secret-id"`, `"`+id+`"`, `"kind":"fact"`, `"kind":"`+kind+`"`,
		`"fictional-secret-scope"`, `"`+scope+`"`, `"active"`, `"`+status+`"`, `"fictional-secret-claim"`, claim).Replace(basic())
	if kind == "person_decision" {
		raw = strings.Replace(raw, `"sourceRef":"fictional-secret-source"`, `"sourceRef":"fictional-secret-source","verbatimStatement":"Fictional owner words."`, 1)
	}
	return fence(strings.TrimSuffix(raw, "}") + extra + "}")
}

// An out-of-scope open obligation or decision is listed in omittedOpen; closed,
// superseded and non-obligation records are not; in-scope records are unchanged.
func TestScopePacketListsOmittedOpenRecords(t *testing.T) {
	long := "x" + strings.Repeat("é", 70) + `\nsecond line`
	f := []MarkdownFile{{"work.md", []byte(
		omittedRecord("w-0412", "work_artifact", "example/shelf-loads", "active", `"Close W-0412."`, "") +
			omittedRecord("obl-ops-estimator", "lane_obligation", "example/ops", "active", `"Before closing the shelf-loads estimator item, run the audit ack.\nDetail line."`, "") +
			omittedRecord("dec-ops-unknown", "person_decision", "example/ops", "unknown", `"`+long+`"`, "") +
			omittedRecord("obl-ops-review", "lane_obligation", "example/ops", "needs_review", `"Review pending."`, "") +
			omittedRecord("obl-ops-old", "lane_obligation", "example/ops", "superseded", `"Old ack rule."`, "") +
			omittedRecord("obl-ops-new", "lane_obligation", "example/ops", "resolved", `"New ack rule, done."`, `,"supersedes":["obl-ops-old"]`) +
			omittedRecord("obl-ops-asserted", "lane_obligation", "example/ops", "active", `"Replaced but still marked active."`, "") +
			omittedRecord("obl-ops-successor", "lane_obligation", "example/ops", "resolved", `"Successor, done."`, `,"supersedes":["obl-ops-asserted"]`) +
			omittedRecord("dec-ops-resolved", "person_decision", "example/ops", "resolved", `"Settled."`, "") +
			omittedRecord("fact-ops", "fact", "example/ops", "active", `"Ops fact."`, ""))}}
	r, e := Evaluate(f)
	if e != nil {
		t.Fatal(e)
	}
	p := decodePacket(t, f, PacketRequest{[]string{"example/shelf-loads"}, MaxPacketBytes, true})
	if !reflect.DeepEqual(p.Records, r.Records[:1]) || !reflect.DeepEqual(p.IncludedIDs, []string{"w-0412"}) {
		t.Fatal("in-scope selection changed")
	}
	cut := "x" + strings.Repeat("é", 59) + "…" // 120 bytes falls mid-rune
	want := []OmittedOpen{
		{"obl-ops-estimator", KindLaneObligation, "example/ops", "Before closing the shelf-loads estimator item, run the audit ack.…", OmittedOpenReason},
		{"dec-ops-unknown", KindPersonDecision, "example/ops", cut, OmittedOpenReason},
		{"obl-ops-review", KindLaneObligation, "example/ops", "Review pending.", OmittedOpenReason},
	}
	if !reflect.DeepEqual(p.OmittedOpen, want) {
		t.Fatalf("omittedOpen = %+v", p.OmittedOpen)
	}
	// Requesting both scopes omits nothing; the section is present and empty.
	p = decodePacket(t, f, PacketRequest{[]string{"example/shelf-loads", "example/ops"}, MaxPacketBytes, true})
	if len(p.OmittedOpen) != 0 || len(p.Records) != len(r.Records) {
		t.Fatal("included record listed as omitted")
	}
	b, _ := ScopePacket(f, PacketRequest{[]string{"example/shelf-loads"}, MaxPacketBytes, false})
	if !bytes.Contains(b, []byte(`"omittedOpen": [`)) || bytes.Contains(b, []byte("omittedIds")) || bytes.Contains(b, []byte("obl-ops-old")) {
		t.Fatal("text packet section")
	}
}

// largeWork is a fictional WORK file written one record per item: resolved
// history under one scope and a few open items under another.
func largeWork(history, open int) []MarkdownFile {
	var b strings.Builder
	b.WriteString("# Fictional work ledger\n\nLane history prose is not selected.\n\n")
	add := func(id, scope, status string) {
		raw := strings.NewReplacer(`"fictional-secret-id"`, `"`+id+`"`, `"fictional-secret-scope"`, `"`+scope+`"`, `"active"`, `"`+status+`"`).Replace(basic())
		b.WriteString(fence(raw) + "\n")
	}
	for i := 0; i < history; i++ {
		add(fmt.Sprintf("w-%04d", i), "example/history", "resolved")
	}
	for i := 0; i < open; i++ {
		add(fmt.Sprintf("w-open-%04d", i), "example/shelf-loads", "active")
	}
	return []MarkdownFile{{"work.md", []byte(b.String())}}
}

// A memory with more than 256 records is validated whole, and a packet that
// includes few of them succeeds; 256 bounds what a packet includes.
func TestScopePacketBoundsIncludedRecordsNotInput(t *testing.T) {
	f := largeWork(290, 10)
	r, e := Evaluate(f)
	if e != nil || r.Summary.RecordCount != 300 {
		t.Fatal("realistic large input refused", e)
	}
	p := decodePacket(t, f, PacketRequest{[]string{"example/shelf-loads"}, MaxPacketBytes, true})
	if len(p.IncludedIDs) != 10 || len(p.Records) != 10 || len(p.OmittedOpen) != 0 || p.IncludedIDs[0] != "w-open-0000" {
		t.Fatal("wrong selection", len(p.IncludedIDs), len(p.OmittedOpen))
	}
	for _, tc := range []struct {
		files []MarkdownFile
		scope string
		ok    bool
	}{
		{largeWork(0, MaxPacketRecords), "example/shelf-loads", true},
		{largeWork(1, MaxPacketRecords+1), "example/shelf-loads", false},
		{largeWork(MaxPacketRecords+1, 1), "example/history", false},
	} {
		b, e := ScopePacket(tc.files, PacketRequest{[]string{tc.scope}, MaxPacketBytes, true})
		if tc.ok {
			if e != nil {
				t.Fatal("bound is inclusive", e)
			}
			continue
		}
		re, ok := e.(*RefusalError)
		if b != nil || !ok || re.Code != RefusalRecordBound || re.RecordID != "" || strings.Contains(e.Error(), "example/") {
			t.Fatal("want record_bound_exceeded with no partial output", e)
		}
	}
	// The input bound, where still hit, names itself distinctly.
	_, e = Evaluate(largeWork(MaxInputRecords, 1))
	if re, ok := e.(*RefusalError); !ok || re.Code != RefusalRecordBound {
		t.Fatal("want record_bound_exceeded on input", e)
	}
}

// TestScopePacketPinsVersionAndBindingDomain fails on a silent packet-format
// change: the version, the text header and the binding domain are literals
// here, not the package constants, so changing any of them needs this test
// changed in the same review.
func TestScopePacketPinsVersionAndBindingDomain(t *testing.T) {
	f := packetFixture(t)
	r, e := Evaluate(f)
	if e != nil || len(r.Records) == 0 {
		t.Fatalf("fixture: %v, %d records", e, len(r.Records))
	}
	req := PacketRequest{[]string{r.Records[0].Scope}, MaxPacketBytes, true}
	b, e := ScopePacket(f, req)
	if e != nil {
		t.Fatal(e)
	}
	var raw map[string]json.RawMessage
	if e = json.Unmarshal(b, &raw); e != nil {
		t.Fatal(e)
	}
	if string(raw["packetVersion"]) != "2" {
		t.Fatalf("packetVersion = %s, want 2", raw["packetVersion"])
	}
	binding, e := json.Marshal(struct {
		Domain  string         `json:"domain"`
		Files   []MarkdownFile `json:"files"`
		Request PacketRequest  `json:"request"`
	}{"cortex-scope-packet-v2", f, req})
	if e != nil {
		t.Fatal(e)
	}
	want := fmt.Sprintf("\"sha256:%x\"", sha256.Sum256(binding))
	if string(raw["binding"]) != want {
		t.Fatalf("binding = %s, want the cortex-scope-packet-v2 domain digest %s", raw["binding"], want)
	}
	req.JSON = false
	text, e := ScopePacket(f, req)
	if e != nil || !bytes.HasPrefix(text, []byte("Cortex exact-scope packet v2\n")) {
		t.Fatalf("text header not pinned to v2: %.40q, %v", text, e)
	}
}
