package cortexref

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/looptender/looptender/internal/cortexrecords"
)

const schemaPath = "../../docs/schemas/cortex-reference-v1.schema.json"

func loadSchema(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.FromSlash(schemaPath))
	if err != nil {
		t.Fatal(err)
	}
	var s map[string]any
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func walk(t *testing.T, v any, path ...string) map[string]any {
	t.Helper()
	for _, p := range path {
		m, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("schema path %v breaks at %q", path, p)
		}
		v = m[p]
	}
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("schema path %v is not an object", path)
	}
	return m
}

func strs(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	sort.Strings(out)
	return out
}

func sorted[T ~string](in []T) []string {
	out := make([]string, len(in))
	for i, v := range in {
		out[i] = string(v)
	}
	sort.Strings(out)
	return out
}

func keys(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func setKeys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// The published schema and the validator must not drift apart: same keys,
// same required fields and same enumerations.
func TestSchemaMatchesValidator(t *testing.T) {
	s := loadSchema(t)
	record := walk(t, s, "$defs", "record")
	omission := walk(t, s, "$defs", "omission")
	provenance := walk(t, record, "properties", "provenance")
	verification := walk(t, record, "properties", "verification")
	shapes := []struct {
		name     string
		obj      map[string]any
		keys     map[string]bool
		required []string
	}{
		{"document", s, documentKeys, documentRequired},
		{"record", record, recordKeys, recordRequired},
		{"omission", omission, omissionKeys, omissionRequired},
		{"provenance", provenance, provenanceKeys, provenanceReq},
		{"verification", verification, verificationKeys, verificationReq},
	}
	for _, sh := range shapes {
		if got, want := keys(walk(t, sh.obj, "properties")), setKeys(sh.keys); !reflect.DeepEqual(got, want) {
			t.Errorf("%s properties = %v, validator %v", sh.name, got, want)
		}
		req := append([]string{}, sh.required...)
		sort.Strings(req)
		if got := strs(sh.obj["required"]); !reflect.DeepEqual(got, req) {
			t.Errorf("%s required = %v, validator %v", sh.name, got, req)
		}
		if sh.obj["additionalProperties"] != false {
			t.Errorf("%s allows additional properties", sh.name)
		}
	}
	enums := []struct {
		name string
		got  any
		want []string
	}{
		{"kind", walk(t, s, "$defs", "kind")["enum"], sorted(Kinds)},
		{"status", walk(t, record, "properties", "status")["enum"], sorted(Statuses)},
		{"provenance.kind", walk(t, provenance, "properties", "kind")["enum"], sorted(ProvenanceKinds)},
		{"verification.kind", walk(t, verification, "properties", "kind")["enum"], sorted(EvidenceKinds)},
		{"coverage", walk(t, s, "properties", "coverage")["enum"], sorted(Coverages)},
		{"omission.reason", walk(t, omission, "properties", "reason")["enum"], sorted(OmissionReasons)},
		{"incomplete", walk(t, record, "properties", "incomplete", "items")["enum"], sorted(Facets)},
	}
	for _, e := range enums {
		if got := strs(e.got); !reflect.DeepEqual(got, e.want) {
			t.Errorf("%s enum = %v, validator %v", e.name, got, e.want)
		}
	}
}

// Compatibility map: every kind, status, provenance and evidence value that
// records v1/v2 accept today has the same spelling and meaning here. The
// reference adds "revoked"; it removes nothing.
func TestRecordsVocabularyIsCovered(t *testing.T) {
	covered := func(name string, have []string, need ...string) {
		set := map[string]bool{}
		for _, h := range have {
			set[h] = true
		}
		for _, n := range need {
			if !set[n] {
				t.Errorf("%s: records value %q has no reference equivalent", name, n)
			}
		}
	}
	covered("kind", sorted(Kinds), string(cortexrecords.KindCoordinatorIdentity), string(cortexrecords.KindLaneObligation), string(cortexrecords.KindWorkArtifact),
		string(cortexrecords.KindControlNote), string(cortexrecords.KindPersonDecision), string(cortexrecords.KindFact))
	covered("status", sorted(Statuses), string(cortexrecords.StatusActive), string(cortexrecords.StatusSuperseded), string(cortexrecords.StatusResolved),
		string(cortexrecords.StatusUnknown), string(cortexrecords.StatusConflict), string(cortexrecords.StatusNeedsReview))
	covered("provenance", sorted(ProvenanceKinds), string(cortexrecords.ProvenanceAgentClaim), string(cortexrecords.ProvenanceRecordedPersonStatement),
		string(cortexrecords.ProvenanceControlReference), string(cortexrecords.ProvenanceArtifactReceipt))
	covered("evidence", sorted(EvidenceKinds), string(cortexrecords.EvidenceNone), string(cortexrecords.EvidenceSupervisorIdle), string(cortexrecords.EvidenceSupervisorCompleted),
		string(cortexrecords.EvidenceLaneCompleted), string(cortexrecords.EvidenceTransferReceipt), string(cortexrecords.EvidenceMergedPR),
		string(cortexrecords.EvidenceControlSnapshot), string(cortexrecords.EvidenceTestRun), string(cortexrecords.EvidencePersonConfirmation))
	for name, pair := range map[string][2]int{
		"id": {MaxIDBytes, cortexrecords.MaxIDBytes}, "scope": {MaxScopeBytes, cortexrecords.MaxScopeBytes}, "claim": {MaxClaimBytes, cortexrecords.MaxClaimBytes},
		"sourceRef": {MaxSourceRefBytes, cortexrecords.MaxSourceRefBytes}, "statement": {MaxStatementBytes, cortexrecords.MaxStatementBytes},
		"refs": {MaxRefsPerList, cortexrecords.MaxRefsPerRecord}, "records": {MaxEntries, cortexrecords.MaxInputRecords},
	} {
		if pair[0] != pair[1] {
			t.Errorf("%s bound %d differs from records bound %d", name, pair[0], pair[1])
		}
	}
}
