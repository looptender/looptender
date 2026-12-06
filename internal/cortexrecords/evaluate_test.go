package cortexrecords

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func basic() string {
	return `{"schemaVersion":1,"id":"fictional-secret-id","kind":"fact","scope":"fictional-secret-scope","claim":"fictional-secret-claim","status":"active","observedAt":"2026-01-01T00:00:00Z","provenance":{"kind":"agent_claim","sourceRef":"fictional-secret-source"}}`
}
func fence(s string) string { return "```cortex-record\n" + s + "\n```\n" }
func evaluateText(s string) (Result, error) {
	return Evaluate([]MarkdownFile{{"fictional-secret-file.md", []byte(s)}})
}
func requireCode(t *testing.T, s string, want RefusalCode) {
	t.Helper()
	r, e := evaluateText(s)
	if e == nil {
		t.Fatalf("accepted invalid input for %s", want)
	}
	re, ok := e.(*RefusalError)
	if !ok || re.Code != want {
		t.Fatalf("want %s got %v", want, e)
	}
	if r.Summary.RecordCount != 0 || len(r.Records) != 0 || strings.Contains(e.Error(), "fictional-secret") {
		t.Fatal("partial/private failure escaped")
	}
}
func TestContinuityFixtures(t *testing.T) {
	for _, name := range []string{"coordinator", "obligation", "artifact", "hold", "conflict"} {
		t.Run(name, func(t *testing.T) {
			raw, e := os.ReadFile("testdata/" + name + ".md")
			if e != nil {
				t.Fatal(e)
			}
			r, e := Evaluate([]MarkdownFile{{name + ".md", raw}})
			if e != nil {
				t.Fatal(e)
			}
			if len(r.Records) != 2 || r.Summary.RecordCount != 2 {
				t.Fatal("lost records")
			}
			for _, rec := range r.Records {
				if rec.GrantsPermission || rec.TrustState != TrustStateUnverified {
					t.Fatal("invented authority")
				}
			}
			switch name {
			case "coordinator", "artifact":
				if r.Records[0].PresentationState != PresentAssertedSuperseded || r.Records[1].EvidenceState != EvidenceStateSuppliedUnverified {
					t.Fatal("asserted relation/evidence lost")
				}
			case "obligation":
				if r.Records[0].EvidenceState != EvidenceStateNotCorrectnessEvidence || !r.Records[0].ReviewNeeded || len(r.UnknownIDs) != 1 || r.UnknownIDs[0] != "obligation" {
					t.Fatal("completion lost unfinished obligation")
				}
			case "hold":
				if !r.Records[0].DecisionPreserved || !r.Records[0].ReviewNeeded || r.Records[1].GrantsPermission {
					t.Fatal("supplied runtime state released person gate")
				}
			case "conflict":
				if len(r.Conflicts) != 1 || r.Summary.ConflictRecordCount != 2 {
					t.Fatal("conflict lost")
				}
				p := PrivateHandoff(r)
				for _, v := range []string{"Service is in the east", "Service is in the west", "https://example.com/east", "https://example.com/west"} {
					if !strings.Contains(p, v) {
						t.Fatal("private handoff dropped source")
					}
				}
			}
		})
	}
}
func TestStrictRecordRefusals(t *testing.T) {
	b := basic()
	cases := []struct {
		name, s string
		code    RefusalCode
	}{
		{"duplicate", strings.Replace(b, `"id":`, `"id":"other","id":`, 1), RefusalDuplicateKey},
		{"case alias", strings.Replace(b, `"id":`, `"ID":"other","id":`, 1), RefusalDuplicateKey},
		{"case only", strings.Replace(b, `"id":`, `"ID":`, 1), RefusalUnknownField},
		{"nested duplicate", strings.Replace(b, `"sourceRef":`, `"sourceRef":"other","sourceRef":`, 1), RefusalDuplicateKey},
		{"nested case", strings.Replace(b, `"sourceRef":`, `"SourceRef":`, 1), RefusalUnknownField},
		{"trailing", b + ` {}`, RefusalTrailingData},
		{"garbage", b + ` trailing-secret`, RefusalTrailingData},
		{"schema", strings.Replace(b, `"schemaVersion":1`, `"schemaVersion":2`, 1), RefusalUnsupportedSchema},
		{"schema float", strings.Replace(b, `"schemaVersion":1`, `"schemaVersion":1.0`, 1), RefusalUnsupportedSchema},
		{"null", strings.Replace(b, `"provenance":{`, `"provenance":null,"other":{`, 1), RefusalUnknownField},
		{"depth", `{"x":` + strings.Repeat(`[`, MaxJSONDepth) + `0` + strings.Repeat(`]`, MaxJSONDepth) + `}`, RefusalJSONDepth},
		{"array bound", `{"x":[` + strings.Repeat(`0,`, MaxRefsPerRecord) + `0]}`, RefusalInputBound},
		{"array root", `[]`, RefusalMalformedJSON},
		{"hash omitted", strings.TrimSuffix(b, "}") + `,"verification":{"kind":"test_run","fileHash":{"sha256":"fictional"}}}`, RefusalUnknownField},
		{"spoof author", strings.TrimSuffix(b, "}") + `,"authorKind":"person"}`, RefusalUnknownField},
		{"spoof authority", strings.TrimSuffix(b, "}") + `,"authority":"authoritative_control"}`, RefusalUnknownField},
		{"bad enum", strings.Replace(b, `"agent_claim"`, `"authoritative_control"`, 1), RefusalInvalidField},
		{"recorder control", strings.Replace(b, `"sourceRef":`, `"recordedBy":"fictional\nrecorder","sourceRef":`, 1), RefusalInvalidField},
		{"person without quote", strings.Replace(b, `"kind":"fact"`, `"kind":"person_decision"`, 1), RefusalMissingVerbatim},
		{"huge claim", strings.Replace(b, "fictional-secret-claim", strings.Repeat("a", MaxClaimBytes+1), 1), RefusalInvalidField},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { requireCode(t, fence(c.s), c.code) })
	}
}
func TestReferencesAndScopes(t *testing.T) {
	a := basic()
	b := strings.ReplaceAll(a, "fictional-secret-id", "second")
	add := func(s, field, ids string) string { return strings.TrimSuffix(s, "}") + `,"` + field + `":` + ids + `}` }
	for _, c := range []struct {
		name, s string
		code    RefusalCode
	}{
		{"duplicate id", fence(a) + fence(a), RefusalDuplicateID},
		{"self", fence(add(a, "supersedes", `["fictional-secret-id"]`)), RefusalSelfReference},
		{"dangling", fence(add(a, "conflictsWith", `["absent"]`)), RefusalDanglingReference},
		{"duplicate reference", fence(add(a, "supersedes", `["second","second"]`)) + fence(b), RefusalDuplicateReference},
		{"scope", fence(add(a, "supersedes", `["second"]`)) + fence(strings.Replace(b, "fictional-secret-scope", "other-scope", 1)), RefusalInvalidScope},
		{"cycle", fence(add(a, "supersedes", `["second"]`)) + fence(add(b, "supersedes", `["fictional-secret-id"]`)), RefusalSupersessionCycle},
		{"orphan superseded", fence(strings.Replace(a, `"active"`, `"superseded"`, 1)), RefusalDanglingReference},
		{"competing successors", fence(a) + fence(add(b, "supersedes", `["fictional-secret-id"]`)) + fence(add(strings.Replace(b, `"second"`, `"third"`, 1), "supersedes", `["fictional-secret-id"]`)), RefusalAmbiguousSupersession},
	} {
		t.Run(c.name, func(t *testing.T) { requireCode(t, c.s, c.code) })
	}
	r, e := evaluateText(fence(add(a, "conflictsWith", `["second"]`)) + fence(add(b, "conflictsWith", `["fictional-secret-id"]`)))
	if e != nil || len(r.Conflicts) != 1 {
		t.Fatal("symmetric conflict not deduplicated", e)
	}
}
func TestFencesBoundsAndPlainMarkdown(t *testing.T) {
	for _, s := range []string{"", "# ordinary memory\ntext", "````markdown\n" + fence(basic()) + "````\n", "~~~markdown\n" + fence(basic()) + "~~~\n"} {
		r, e := evaluateText(s)
		if e != nil || r.Summary.RecordCount != 0 || r.Summary.PlainMarkdownFiles != 1 {
			t.Fatal("plain compatibility", e)
		}
	}
	for _, s := range []string{"```cortex-record\n" + basic(), " ```cortex-record\n" + basic() + "\n```", "~~~cortex-record\n" + basic() + "\n~~~", "```cortex-record json\n{}\n```", "```cortex-record\n{}\n````"} {
		requireCode(t, s, RefusalMalformedFence)
	}
	requireCode(t, fence(strings.Repeat(" ", MaxBlockBytes)), RefusalInputBound)
	requireCode(t, strings.Repeat("x", MaxFileBytes+1), RefusalInputBound)
	requireCode(t, "\xff", RefusalInvalidUTF8)
	requireCode(t, strings.Repeat(fence(basic()), MaxInputRecords+1), RefusalRecordBound)
	files := make([]MarkdownFile, MaxFiles+1)
	if _, e := Evaluate(files); e == nil {
		t.Fatal("file count")
	}
	files = nil
	for i := 0; i < 9; i++ {
		files = append(files, MarkdownFile{RelativePath: strings.Repeat("a", i+1) + ".md", Content: []byte(strings.Repeat("x", MaxFileBytes))})
	}
	if _, e := Evaluate(files); e == nil {
		t.Fatal("total bound")
	}
	for _, p := range []string{"../private.md", "/private.md", "a/../b.md", "."} {
		if _, e := Evaluate([]MarkdownFile{{p, []byte("plain")}}); e == nil {
			t.Fatal("bad path")
		}
	}
}
func TestDefaultSummaryPrivacyAndUnverifiedEvidence(t *testing.T) {
	for _, kind := range []string{"test_run", "merged_pr", "person_confirmation", "supervisor_idle", "supervisor_completed", "lane_completed"} {
		s := strings.TrimSuffix(basic(), "}") + `,"verification":{"kind":"` + kind + `","ref":"fictional-secret-evidence"}}`
		r, e := evaluateText(fence(s))
		if e != nil {
			t.Fatal(e)
		}
		raw, e := json.Marshal(r.Summary)
		if e != nil || strings.Contains(string(raw), "fictional-secret") {
			t.Fatal("summary leak")
		}
		want := EvidenceStateSuppliedUnverified
		if kind == "supervisor_idle" || kind == "supervisor_completed" || kind == "lane_completed" {
			want = EvidenceStateNotCorrectnessEvidence
		}
		if r.Records[0].GrantsPermission || r.Records[0].EvidenceState != want {
			t.Fatal("evidence promoted")
		}
	}
}

func TestExplicitConflictSurvivesSupersession(t *testing.T) {
	// Competing successors are representable without silently choosing a winner.
	old := basic()
	newer := strings.ReplaceAll(old, "fictional-secret-id", "newer")
	other := strings.ReplaceAll(old, "fictional-secret-id", "other")
	newer = strings.TrimSuffix(newer, "}") + `,"supersedes":["fictional-secret-id"],"conflictsWith":["other"]}`
	other = strings.TrimSuffix(other, "}") + `,"supersedes":["fictional-secret-id"],"conflictsWith":["fictional-secret-id"]}`
	r, e := evaluateText(fence(old) + fence(newer) + fence(other))
	if e != nil {
		t.Fatal(e)
	}
	if len(r.Conflicts) != 2 || len(r.Records) != 3 || r.Records[0].PresentationState != PresentUnresolvedConflict || len(r.Records[0].AssertedSupersededBy) != 2 {
		t.Fatal("supersession hid a conflicting source or chose a winner")
	}
	for _, rec := range r.Records {
		if rec.GrantsPermission || !strings.Contains(PrivateHandoff(r), rec.ID) {
			t.Fatal("authority or retention")
		}
	}
}

// Conflict pairs and peers come out in ascending input order, whatever order
// the declarations appear in.
func TestConflictPairOrderFollowsInput(t *testing.T) {
	rec := func(id, conflicts string) string {
		raw := strings.Replace(basic(), `"fictional-secret-id"`, `"`+id+`"`, 1)
		if conflicts != "" {
			raw = strings.TrimSuffix(raw, "}") + `,"conflictsWith":[` + conflicts + `]}`
		}
		return fence(raw)
	}
	r, e := evaluateText(rec("a", "") + rec("b", "") + rec("c", `"b"`) + rec("d", `"a"`) + rec("e", `"b","a"`))
	if e != nil {
		t.Fatal(e)
	}
	var got []string
	for _, c := range r.Conflicts {
		got = append(got, c.First.ID+"-"+c.Second.ID)
	}
	if strings.Join(got, " ") != "a-d a-e b-c b-e" {
		t.Fatal("conflict order", got)
	}
	if strings.Join(r.Records[0].ConflictPeers, " ") != "d e" || strings.Join(r.Records[1].ConflictPeers, " ") != "c e" || strings.Join(r.Records[4].ConflictPeers, " ") != "a b" {
		t.Fatal("peer order", r.Records[0].ConflictPeers, r.Records[1].ConflictPeers, r.Records[4].ConflictPeers)
	}
}
