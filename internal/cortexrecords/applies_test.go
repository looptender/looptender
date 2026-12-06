package cortexrecords

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// crossScopeWork is a fictional memory shaped like the selection test: the
// requested scope holds a work item, and a sibling scope holds an obligation
// that governs closing it. appliesTo is spliced into the obligation when set.
func crossScopeWork(appliesTo string) []MarkdownFile {
	extra := ""
	if appliesTo != "" {
		extra = `,"appliesTo":` + appliesTo
	}
	return []MarkdownFile{{"work.md", []byte("# Fictional work\n\n" +
		omittedRecord("w-0412", "work_artifact", "example/shelf-loads", "active", `"Close W-0412."`, "") +
		omittedRecord("obl-ops-ack", "lane_obligation", "example/ops", "active", `"Before closing any shelf-loads item, run the audit ack."`, extra) +
		omittedRecord("fact-ops", "fact", "example/ops", "active", `"Ops fact."`, ""))}}
}

// The control: the same cross-scope obligation is left out of an exact-scope
// packet without appliesTo (only listed in omittedOpen) and included with it.
func TestScopePacketAppliesToControl(t *testing.T) {
	req := PacketRequest{[]string{"example/shelf-loads"}, MaxPacketBytes, true}

	without := decodePacket(t, crossScopeWork(""), req)
	if !reflect.DeepEqual(without.IncludedIDs, []string{"w-0412"}) || len(without.AppliedAcross) != 0 {
		t.Fatalf("without appliesTo: included %v, appliedAcross %v", without.IncludedIDs, without.AppliedAcross)
	}
	if len(without.OmittedOpen) != 1 || without.OmittedOpen[0].ID != "obl-ops-ack" {
		t.Fatalf("without appliesTo the obligation should only be listed as omitted: %+v", without.OmittedOpen)
	}

	with := decodePacket(t, crossScopeWork(`["example/shelf-loads"]`), req)
	if !reflect.DeepEqual(with.IncludedIDs, []string{"w-0412", "obl-ops-ack"}) {
		t.Fatalf("with appliesTo: included %v", with.IncludedIDs)
	}
	if want := []AppliedAcross{{"obl-ops-ack", "example/ops", []string{"example/shelf-loads"}}}; !reflect.DeepEqual(with.AppliedAcross, want) {
		t.Fatalf("appliedAcross = %+v", with.AppliedAcross)
	}
	if len(with.OmittedOpen) != 0 {
		t.Fatalf("an included record is listed as omitted: %+v", with.OmittedOpen)
	}
	if got := with.Records[1]; got.Scope != "example/ops" || !reflect.DeepEqual(got.AppliesTo, []string{"example/shelf-loads"}) {
		t.Fatalf("included record lost its own scope or appliesTo: %+v", got.Record)
	}
	if without.Binding == with.Binding {
		t.Fatal("binding ignored the appliesTo bytes")
	}
}

func TestScopePacketAppliesToPatterns(t *testing.T) {
	for _, tc := range []struct {
		appliesTo string
		scopes    []string
		included  bool
		matched   []string
	}{
		{`["example/*"]`, []string{"example/shelf-loads"}, true, []string{"example/shelf-loads"}},
		{`["other/*","example/*"]`, []string{"example/shelf-loads"}, true, []string{"example/shelf-loads"}},
		{`["example/shelf-loads"]`, []string{"example/ops", "example/shelf-loads"}, true, nil}, // own scope requested
		{`["example/shelf-loads"]`, []string{"example/fixtures"}, false, nil},
		{`["exam/*"]`, []string{"example/shelf-loads"}, false, nil}, // a prefix stops at "/"
	} {
		f := crossScopeWork(tc.appliesTo)
		if tc.scopes[0] == "example/fixtures" {
			f[0].Content = append(f[0].Content, omittedRecord("w-fix", "work_artifact", "example/fixtures", "active", `"Fixture."`, "")...)
		}
		p := decodePacket(t, f, PacketRequest{tc.scopes, MaxPacketBytes, true})
		got := false
		for _, id := range p.IncludedIDs {
			got = got || id == "obl-ops-ack"
		}
		if got != tc.included {
			t.Fatalf("%s for %v: included = %v", tc.appliesTo, tc.scopes, got)
		}
		var matched []string
		for _, a := range p.AppliedAcross {
			matched = append(matched, a.MatchedScopes...)
		}
		if !reflect.DeepEqual(matched, tc.matched) {
			t.Fatalf("%s for %v: matched = %v", tc.appliesTo, tc.scopes, matched)
		}
	}
	// A pattern never matches its bare prefix scope.
	if appliesMatch("example/*", "example") || appliesMatch("example/*", "example/") || !appliesMatch("example/*", "example/a/b") {
		t.Fatal("pattern boundary")
	}
}

// A requested scope no record has is known only when an appliesTo entry names
// it exactly; a pattern does not make a mistyped scope known.
func TestScopePacketAppliesToKnownScopes(t *testing.T) {
	req := PacketRequest{[]string{"example/new-area"}, MaxPacketBytes, true}
	p := decodePacket(t, crossScopeWork(`["example/new-area"]`), req)
	if !reflect.DeepEqual(p.IncludedIDs, []string{"obl-ops-ack"}) {
		t.Fatalf("included %v", p.IncludedIDs)
	}
	b, e := ScopePacket(crossScopeWork(`["example/*"]`), req)
	if re, ok := e.(*RefusalError); b != nil || !ok || re.Code != RefusalUnknownPacketScope {
		t.Fatal("a pattern made an unknown scope known", e)
	}
}

// Records included through appliesTo count toward the packet's record bound.
func TestScopePacketAppliesToCountsTowardBound(t *testing.T) {
	f := largeWork(MaxPacketRecords, 1)
	f[0].Content = []byte(strings.ReplaceAll(string(f[0].Content), `"scope":"example/history"`, `"scope":"example/history","appliesTo":["example/shelf-loads"]`))
	b, e := ScopePacket(f, PacketRequest{[]string{"example/shelf-loads"}, MaxPacketBytes, true})
	if re, ok := e.(*RefusalError); b != nil || !ok || re.Code != RefusalRecordBound {
		t.Fatal("want record_bound_exceeded", e)
	}
}

func TestAppliesToValidation(t *testing.T) {
	with := func(v string) string {
		return fence(strings.Replace(basic(), `"scope":"fictional-secret-scope"`, `"scope":"fictional-secret-scope","appliesTo":`+v, 1))
	}
	for _, v := range []string{
		`[]`, `null`, `"example/ops"`, `[1]`, `[""]`, `["*"]`, `["/*"]`, `["example*"]`,
		`["example/**"]`, `["example/*/x"]`, `["*/ops"]`, `["bad scope"]`,
		`["example/ops","example/ops"]`, `["fictional-secret-scope"]`,
		`["` + strings.Repeat("a", MaxScopeBytes+1) + `"]`,
		`["` + strings.Repeat("a", MaxScopeBytes-1) + `/*"]`,
	} {
		requireCode(t, with(v), RefusalInvalidField)
	}
	refs := make([]string, MaxRefsPerRecord+1)
	for i := range refs {
		refs[i] = `"example/s` + strings.Repeat("x", i) + `"`
	}
	requireCode(t, with("["+strings.Join(refs, ",")+"]"), RefusalInputBound)
	requireCode(t, fence(strings.Replace(basic(), `"scope"`, `"appliesto":["example/ops"],"scope"`, 1)), RefusalUnknownField)

	for _, v := range []string{`["example/ops"]`, `["example/*","other/x.y:z-1"]`, `["fictional-secret-scope/*"]`} {
		if _, e := evaluateText(with(v)); e != nil {
			t.Fatalf("%s refused: %v", v, e)
		}
	}
	// Absent appliesTo adds nothing to existing records' encoding.
	r, e := evaluateText(fence(basic()))
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(r.Records[0])
	if strings.Contains(string(raw), "appliesTo") {
		t.Fatal("absent appliesTo encoded")
	}
}
