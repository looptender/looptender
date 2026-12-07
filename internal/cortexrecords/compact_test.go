package cortexrecords

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

// compactCorpus is fictional memory that exercises every field the compact
// form carries: multi-line and empty-line claims, quoting, verbatim person
// statements, appliesTo selection, supersession of a person decision, a
// conflict, evidence of both kinds, feedback, non-UTC times, a gap in block
// indexes and out-of-scope open records.
func compactCorpus(t *testing.T) []MarkdownFile {
	t.Helper()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rec := func(r Record) string {
		r.SchemaVersion = 1
		if r.ObservedAt.IsZero() {
			r.ObservedAt = at
		}
		if r.Provenance.Kind == "" {
			r.Provenance = Provenance{Kind: ProvenanceAgentClaim, SourceRef: "example-source:" + r.ID}
		}
		if r.Kind == KindPersonDecision && r.Provenance.VerbatimStatement == "" {
			r.Provenance = Provenance{Kind: ProvenanceRecordedPersonStatement, SourceRef: "example-chat:" + r.ID, VerbatimStatement: "Fictional owner words.\nSecond line."}
		}
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return fence(string(b))
	}
	work := rec(Record{ID: "w-1", Kind: KindWorkArtifact, Scope: "example/shelf-loads", Status: StatusResolved,
		Claim: "Shipped the loader.\n\n  Indented \"quoted\" line, with = and , and \\ backslash.", Verification: &Verification{Kind: EvidenceMergedPR, Ref: "example PR 12"}}) +
		rec(Record{ID: "w-2", Kind: KindWorkArtifact, Scope: "example/shelf-loads", Status: StatusActive, Claim: "Lane says idle.", Verification: &Verification{Kind: EvidenceSupervisorIdle}}) +
		rec(Record{ID: "dec-port-a", Kind: KindPersonDecision, Scope: "example/staging", Status: StatusSuperseded, Claim: "Staging listens on 7300."}) +
		rec(Record{ID: "dec-port-b", Kind: KindPersonDecision, Scope: "example/staging", Status: StatusActive, Claim: "Staging moves to 7311.",
			Supersedes: []string{"dec-port-a"}, ObservedAt: time.Date(2026, 3, 2, 10, 15, 30, 500000000, time.FixedZone("", 7*3600))}) +
		rec(Record{ID: "c-1", Kind: KindFact, Scope: "example/staging", Status: StatusConflict, Claim: "Cache is warm.", ConflictsWith: []string{"c-2"}}) +
		rec(Record{ID: "c-2", Kind: KindFact, Scope: "example/staging", Status: StatusActive, Claim: "Cache is cold."}) +
		rec(Record{ID: "x-1", Kind: KindControlNote, Scope: "example/rules", Status: StatusNeedsReview, Claim: "Hold before release.", AppliesTo: []string{"example/shelf-loads", "example/staging"}}) +
		rec(Record{ID: "obl-ops", Kind: KindLaneObligation, Scope: "example/ops", Status: StatusActive, Claim: "Run the audit ack.\nDetail."}) +
		rec(Record{ID: "dec-ops", Kind: KindPersonDecision, Scope: "example/ops", Status: StatusUnknown, Claim: "Pick a vendor. | not a separator"})
	notes := "Prose between records is not selected.\n\n" + rec(Record{ID: "coord", Kind: KindCoordinatorIdentity, Scope: "example/rules", Status: StatusActive,
		Claim: "Coordinator is example-thread-1.", Provenance: Provenance{Kind: ProvenanceControlReference, SourceRef: "example ref with spaces", RecordedBy: "example person"}})
	return []MarkdownFile{{"work.md", []byte(work)}, {"rules notes.md", []byte(notes)}}
}

func compactRoundTrip(t *testing.T, files []MarkdownFile, req PacketRequest) []byte {
	t.Helper()
	want, err := ScopePacket(files, req)
	if err != nil {
		t.Fatalf("v3: %v", err)
	}
	c, err := CompactPacket(files, req)
	if err != nil {
		t.Fatalf("compact: %v", err)
	}
	got, err := DecodeCompactPacket(c)
	if err != nil {
		t.Fatalf("decode: %v\n%s", err, c)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("round trip differs\ncompact:\n%s\nwant:\n%s\ngot:\n%s", c, want, got)
	}
	return c
}

// Every fixture and request decodes back to the identical packet v3 bytes,
// in text and JSON request modes.
func TestCompactPacketRoundTripsToPacketV3(t *testing.T) {
	cases := []struct {
		name   string
		files  []MarkdownFile
		scopes [][]string
	}{
		{"packet fixture", packetFixture(t), [][]string{{"example/coordinator"}, {"example/conflict", "example/coordinator"}, {"example-prefix-extra"}}},
		{"corpus", compactCorpus(t), [][]string{{"example/shelf-loads"}, {"example/staging"}, {"example/rules", "example/staging"},
			{"example/ops", "example/shelf-loads", "example/staging", "example/rules"}}},
		{"large", largeWork(300, 3), [][]string{{"example/shelf-loads"}}},
	}
	for _, name := range []string{"artifact", "conflict", "coordinator", "feedback", "hold", "obligation"} {
		b, err := os.ReadFile("testdata/" + name + ".md")
		if err != nil {
			t.Fatal(err)
		}
		cases = append(cases, struct {
			name   string
			files  []MarkdownFile
			scopes [][]string
		}{name, []MarkdownFile{{name + ".md", b}}, [][]string{{"example/project"}}})
	}
	for _, c := range cases {
		for _, scopes := range c.scopes {
			for _, asJSON := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%v/%v", c.name, scopes, asJSON), func(t *testing.T) {
					compactRoundTrip(t, c.files, PacketRequest{scopes, MaxPacketBytes, asJSON})
				})
			}
		}
	}
}

// The corpus output shows the fields a reader needs, once each, in a fixed
// layout; two renders are identical.
func TestCompactPacketIsDeterministicAndCarriesTheCorpus(t *testing.T) {
	req := PacketRequest{[]string{"example/shelf-loads", "example/staging"}, MaxPacketBytes, false}
	c := compactRoundTrip(t, compactCorpus(t), req)
	again, _ := CompactPacket(compactCorpus(t), req)
	if !bytes.Equal(c, again) {
		t.Fatal("not deterministic")
	}
	for _, want := range []string{
		"\n~ work.md\n# example/shelf-loads\n@w-1 artifact resolved t=",
		` ev=merged_pr evref="example PR 12"`,
		"\n| Shipped the loader.\n|\n|   Indented \"quoted\" line, with = and , and \\ backslash.\n",
		"@dec-port-a decision superseded ", " sby=dec-port-b",
		"t=2026-03-02T03:15:30.5Z", " sup=dec-port-a",
		" cw=c-2 cp=c-2", " via=example/shelf-loads,example/staging",
		"\nv| Fictional owner words.\n",
		"\nomitted-open 2 (", "\n- obl-ops obligation example/ops | Run the audit ack.…\n",
		"\n- dec-ops decision example/ops | Pick a vendor. | not a separator\n",
		"\nend\n",
	} {
		if !strings.Contains(string(c), want) {
			t.Errorf("missing %q in\n%s", want, c)
		}
	}
}

func compactRefused(t *testing.T, b []byte) {
	t.Helper()
	var r *RefusalError
	if _, err := DecodeCompactPacket(b); !errors.As(err, &r) || r.Code != RefusalCompactPacket {
		t.Fatalf("not refused (%v):\n%s", err, b)
	}
}

// Every strict prefix refuses, so truncation is never read as a smaller packet.
func TestCompactPacketRefusesTruncation(t *testing.T) {
	c := compactRoundTrip(t, compactCorpus(t), PacketRequest{[]string{"example/staging"}, MaxPacketBytes, false})
	for i := 0; i < len(c); i++ {
		if _, err := DecodeCompactPacket(c[:i]); err == nil {
			t.Fatalf("prefix of %d/%d bytes decoded", i, len(c))
		}
	}
}

// Structural edits refuse; an edit inside a claim decodes to a different
// packet, which is what the self-check in CompactPacket compares against.
func TestCompactPacketRefusesStructuralEdits(t *testing.T) {
	c := string(compactRoundTrip(t, compactCorpus(t), PacketRequest{[]string{"example/staging", "example/rules"}, MaxPacketBytes, false}))
	for name, edit := range map[string]func(string) string{
		"legend changed": func(s string) string {
			return strings.Replace(s, "resolved means completion is claimed", "resolved means done", 1)
		},
		"record dropped":   func(s string) string { return strings.Replace(s, "records 6\n", "records 5\n", 1) },
		"record added":     func(s string) string { return strings.Replace(s, "records 6\n", "records 7\n", 1) },
		"unknown key":      func(s string) string { return strings.Replace(s, " t=", " zz=1 t=", 1) },
		"duplicate key":    func(s string) string { return strings.Replace(s, " t=", " src=x t=", 1) },
		"unknown kind":     func(s string) string { return strings.Replace(s, " decision superseded ", " decree superseded ", 1) },
		"unknown status":   func(s string) string { return strings.Replace(s, " decision superseded ", " decision gone ", 1) },
		"missing time":     func(s string) string { return strings.Replace(s, "t=2026-03-02T03:15:30.5Z ", "", 1) },
		"bad time":         func(s string) string { return strings.Replace(s, "t=2026-03-02T03:15:30.5Z", "t=yesterday", 1) },
		"claim removed":    func(s string) string { return strings.Replace(s, "| Cache is cold.\n", "", 1) },
		"omission dropped": func(s string) string { return strings.Replace(s, "omitted-open 2 (", "omitted-open 1 (", 1) },
		"trailing line":    func(s string) string { return s + "extra\n" },
		"no end":           func(s string) string { return strings.TrimSuffix(s, "end\n") },
		"reordered fields": func(s string) string {
			return strings.Replace(s, "t=2026-01-01T00:00:00Z p=agent src=example-source:c-2", "src=example-source:c-2 p=agent t=2026-01-01T00:00:00Z", 1)
		},
		"needless quoting": func(s string) string {
			return strings.Replace(s, "src=example-source:c-2", `src="example-source:c-2"`, 1)
		},
		"derived state": func(s string) string {
			return strings.Replace(s, "src=example-source:c-2", "src=example-source:c-2 state=unresolved_conflict", 1)
		},
		"redundant block": func(s string) string {
			return strings.Replace(s, "src=example-source:c-1 ", "src=example-source:c-1 b=5 ", 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := edit(c)
			if m == c {
				t.Fatal("edit did not apply")
			}
			compactRefused(t, []byte(m))
		})
	}
	changed, err := DecodeCompactPacket([]byte(strings.Replace(c, "| Cache is cold.", "| Cache is hot.", 1)))
	original, _ := DecodeCompactPacket([]byte(c))
	if err != nil || bytes.Equal(changed, original) {
		t.Fatal("claim edit not visible after decode")
	}
}

// A packet value the form cannot carry refuses instead of rendering without it.
func TestCompactPacketRefusesWhatItCannotCarry(t *testing.T) {
	files := compactCorpus(t)
	req := PacketRequest{[]string{"example/staging"}, MaxPacketBytes, false}
	for name, mutate := range map[string]func(*scopePacket){
		"unknown kind":    func(p *scopePacket) { p.Records[0].Kind = "invented" },
		"permission":      func(p *scopePacket) { p.Records[0].GrantsPermission = true },
		"trust state":     func(p *scopePacket) { p.Records[0].TrustState = "verified" },
		"omission reason": func(p *scopePacket) { p.OmittedOpen[0].WhyOmitted = "other" },
		"applied out of order": func(p *scopePacket) {
			p.AppliedAcross = append(p.AppliedAcross, AppliedAcross{p.Records[0].ID, p.Records[0].Scope, []string{"example/staging"}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			p, err := buildScopePacket(files, req)
			if err != nil {
				t.Fatal(err)
			}
			mutate(&p)
			out, err := renderCompact(p)
			if err != nil {
				return
			}
			back, err := decodeCompact(out)
			if err != nil {
				return
			}
			a, _ := json.Marshal(p)
			b, _ := json.Marshal(back)
			if bytes.Equal(a, b) {
				t.Fatal("mutation survived: the round-trip check could not see it")
			}
		})
	}
	// Overrides keep values the derivation would not produce.
	p, _ := buildScopePacket(files, req)
	p.Records[0].PresentationState, p.Records[0].ReviewNeeded, p.Records[0].ReviewReasons = PresentNeedsReview, true, nil
	p.Records[1].EvidenceState, p.Records[1].DecisionPreserved = EvidenceStateSuppliedUnverified, true
	out, err := renderCompact(p)
	if err != nil {
		t.Fatal(err)
	}
	back, err := decodeCompact(out)
	a, _ := json.Marshal(p)
	b, _ := json.Marshal(back)
	if err != nil || !bytes.Equal(a, b) || !strings.Contains(string(out), " state=needs_review") || !strings.Contains(string(out), " rr=- rn=1") {
		t.Fatalf("override lost (%v):\n%s", err, out)
	}
}

// The request budget bounds the compact bytes, as it bounds packet v3.
func TestCompactPacketBudget(t *testing.T) {
	files := compactCorpus(t)
	// The request, including its budget, is part of the output, so size the
	// budget from an output that already carries a budget of the same width.
	c, err := CompactPacket(files, PacketRequest{[]string{"example/staging"}, 9999, false})
	if err != nil || len(c) < 1000 || len(c) > 9999 {
		t.Fatalf("sizing: %v %d", err, len(c))
	}
	if _, err := CompactPacket(files, PacketRequest{[]string{"example/staging"}, len(c), false}); err != nil {
		t.Fatalf("exact budget: %v", err)
	}
	var r *RefusalError
	if _, err := CompactPacket(files, PacketRequest{[]string{"example/staging"}, len(c) - 1, false}); !errors.As(err, &r) || r.Code != RefusalPacketOverflow {
		t.Fatalf("over budget: %v", err)
	}
	if _, err := CompactPacket(files, PacketRequest{[]string{"example/nowhere"}, MaxPacketBytes, false}); !errors.As(err, &r) || r.Code != RefusalUnknownPacketScope {
		t.Fatalf("selection refusals shared: %v", err)
	}
}

// approxTokens is the gate's documented token approximation, used because no
// provider tokenizer is available offline. It follows the GPT-2 style
// pre-tokenizer that byte-level BPE tokenizers share: a word with its leading
// space, digits in groups of three, punctuation runs, and whitespace runs.
// Words longer than six letters count one token per six letters, punctuation
// one token per two characters, and each whitespace run one token (BPE
// vocabularies hold long runs of spaces). It is a proxy for comparing two
// renderings of the same records, not a price; a provider count supersedes it.
func approxTokens(s string) int {
	n := 0
	class := func(r rune) int {
		switch {
		case unicode.IsLetter(r):
			return 1
		case unicode.IsDigit(r):
			return 2
		case unicode.IsSpace(r):
			return 3
		}
		return 4
	}
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		c := class(r)
		if r == ' ' && i+w < len(s) {
			if next, _ := utf8.DecodeRuneInString(s[i+w:]); class(next) != 3 {
				i += w // a single space joins the following piece
				continue
			}
		}
		j, runes := i, 0
		for j < len(s) {
			r2, w2 := utf8.DecodeRuneInString(s[j:])
			if class(r2) != c {
				break
			}
			j, runes = j+w2, runes+1
		}
		switch c {
		case 1:
			n += (runes + 5) / 6
		case 2:
			n += (runes + 2) / 3
		case 3:
			n++
		default:
			n += (runes + 1) / 2
		}
		i = j
	}
	return n
}

func TestApproxTokens(t *testing.T) {
	for s, want := range map[string]int{"": 0, "hello world": 2, "  \"id\": \"w-1\",\n": 10, "2026": 2, "internationalization": 4} {
		if got := approxTokens(s); got != want {
			t.Errorf("approxTokens(%q) = %d, want %d", s, got, want)
		}
	}
}

type gateRow struct {
	name                    string
	v3Bytes, compactBytes   int
	v3Tokens, compactTokens int
}

func (g gateRow) saving() (bytesPct, tokensPct float64) {
	return 100 * (1 - float64(g.compactBytes)/float64(g.v3Bytes)), 100 * (1 - float64(g.compactTokens)/float64(g.v3Tokens))
}

func measure(t *testing.T, name string, files []MarkdownFile, req PacketRequest) gateRow {
	t.Helper()
	v3, err := ScopePacket(files, req)
	if err != nil {
		t.Fatal(err)
	}
	c := compactRoundTrip(t, files, req)
	return gateRow{name, len(v3), len(c), approxTokens(string(v3)), approxTokens(string(c))}
}

// The zero-token gate on committed fictional fixtures: the same records in
// packet v3 text and in compact form, each decoding to the same packet. The
// redesign's bar is at least 30% fewer approximate tokens on fictional
// fixtures (not measured with a model).
func TestCompactPacketZeroTokenGate(t *testing.T) {
	rows := []gateRow{
		measure(t, "corpus, all scopes", compactCorpus(t), PacketRequest{[]string{"example/ops", "example/shelf-loads", "example/staging", "example/rules"}, MaxPacketBytes, false}),
		measure(t, "large work, open items", largeWork(300, 20), PacketRequest{[]string{"example/shelf-loads"}, MaxPacketBytes, false}),
	}
	for _, r := range rows {
		b, tk := r.saving()
		t.Logf("%s: v3 %d B / ~%d tok; compact %d B / ~%d tok; saving %.1f%% bytes, %.1f%% approx tokens", r.name, r.v3Bytes, r.v3Tokens, r.compactBytes, r.compactTokens, b, tk)
		if tk < 30 || b < 30 {
			t.Errorf("%s: saving below the 30%% gate", r.name)
		}
	}
}

// TestCompactPacketGateOnMemoryDir measures a fictional memory outside the
// repository when CORTEX_COMPACT_GATE_DIR names it. Each subdirectory with a
// scopes.txt (one scope per line) and *.md files is one case. Only counts are
// printed, never content.
func TestCompactPacketGateOnMemoryDir(t *testing.T) {
	dir := os.Getenv("CORTEX_COMPACT_GATE_DIR")
	if dir == "" {
		t.Skip("CORTEX_COMPACT_GATE_DIR not set")
	}
	cases, err := filepath.Glob(filepath.Join(dir, "*", "scopes.txt"))
	if err != nil || len(cases) == 0 {
		t.Fatal("no cases")
	}
	var total gateRow
	for _, sc := range cases {
		root := filepath.Dir(sc)
		raw, _ := os.ReadFile(sc)
		scopes := strings.Fields(string(raw))
		var files []MarkdownFile
		paths, _ := filepath.Glob(filepath.Join(root, "*.md"))
		for i, p := range paths {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, MarkdownFile{fmt.Sprintf("file-%03d.md", i+1), b})
		}
		r := measure(t, filepath.Base(root), files, PacketRequest{scopes, 262144, false})
		b, tk := r.saving()
		t.Logf("%s: %d files; v3 %d B / ~%d tok; compact %d B / ~%d tok; saving %.1f%% bytes, %.1f%% approx tokens",
			r.name, len(files), r.v3Bytes, r.v3Tokens, r.compactBytes, r.compactTokens, b, tk)
		total.v3Bytes, total.compactBytes = total.v3Bytes+r.v3Bytes, total.compactBytes+r.compactBytes
		total.v3Tokens, total.compactTokens = total.v3Tokens+r.v3Tokens, total.compactTokens+r.compactTokens
	}
	b, tk := total.saving()
	t.Logf("all cases: v3 %d B / ~%d tok; compact %d B / ~%d tok; saving %.1f%% bytes, %.1f%% approx tokens", total.v3Bytes, total.v3Tokens, total.compactBytes, total.compactTokens, b, tk)
}
