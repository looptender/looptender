package cortexrecords

import (
	"strings"
	"testing"
)

const importedRecord = `{"schemaVersion":3,"id":"changelog-voice","kind":"fact","scope":"example/project","claim":"Changelog entries describe what changed for a user","status":"active","observedAt":"2030-01-04T00:00:00Z","provenance":{"kind":"import","sourceRef":"import:bb:3f9c2a1b@2030-01-04"}}`

const importedDecision = `{"schemaVersion":3,"id":"release-window","kind":"person_decision","scope":"example/project","claim":"Ship on Thursdays","status":"active","observedAt":"2030-01-04T00:00:00Z","provenance":{"kind":"import","sourceRef":"import:bb:3f9c2a1b@2030-01-04","verbatimStatement":"ship thursdays"},"supersedes":["release-window-old"]}`

const olderDecision = `{"schemaVersion":1,"id":"release-window-old","kind":"person_decision","scope":"example/project","claim":"Ship on Tuesdays","status":"superseded","observedAt":"2030-01-02T00:00:00Z","provenance":{"kind":"recorded_person_statement","sourceRef":"import:bb:3f9c2a1b@2030-01-04","verbatimStatement":"ship tuesdays"}}`

func TestImportProvenanceIsReadBesideOlderRecords(t *testing.T) {
	res, err := evaluateText(fence(importedRecord) + fence(importedDecision) + fence(olderDecision))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Records) != 3 || res.Summary.CountsByProvenanceKind[ProvenanceImport] != 2 || res.Summary.CountsByProvenanceKind[ProvenanceRecordedPersonStatement] != 1 {
		t.Fatalf("%+v", res.Summary)
	}
	r := res.Records[0]
	if r.SchemaVersion != 3 || r.Provenance.Kind != ProvenanceImport || r.Provenance.SourceRef != "import:bb:3f9c2a1b@2030-01-04" || r.GrantsPermission || r.TrustState != TrustStateUnverified {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(PrivateHandoff(res), `"provenance":{"kind":"import","sourceRef":"import:bb:3f9c2a1b@2030-01-04"}`) {
		t.Fatal("the handoff lost the import kind")
	}
}

func TestImportProvenanceAndItsVersionGoTogether(t *testing.T) {
	for name, c := range map[string]struct {
		from, to string
		code     RefusalCode
		field    string
	}{
		"version 1":        {`"schemaVersion":3`, `"schemaVersion":1`, RefusalInvalidField, "provenance.kind"},
		"another kind":     {`"kind":"import"`, `"kind":"agent_claim"`, RefusalInvalidField, "provenance.kind"},
		"feedback":         {`"status":"active"`, `"status":"active","feedback":{}`, RefusalUnknownField, ""},
		"a later version":  {`"schemaVersion":3`, `"schemaVersion":4`, RefusalUnsupportedSchema, ""},
		"decision, silent": {`"kind":"fact"`, `"kind":"person_decision"`, RefusalMissingVerbatim, "provenance.verbatimStatement"},
	} {
		t.Run(name, func(t *testing.T) {
			if code, field := refusalField(t, fence(strings.Replace(importedRecord, c.from, c.to, 1))); code != c.code || field != c.field {
				t.Fatalf("got %s %q, want %s %q", code, field, c.code, c.field)
			}
		})
	}
}

func TestImportProvenanceRoundTripsThroughCompactPackets(t *testing.T) {
	files := []MarkdownFile{{RelativePath: "imported.md", Content: []byte(fence(importedRecord) + fence(importedDecision) + fence(olderDecision))}}
	c := compactRoundTrip(t, files, PacketRequest{Scopes: []string{"example/project"}, MaxBytes: 256 << 10})
	if !strings.Contains(string(c), "p=import src=import:bb:3f9c2a1b@2030-01-04 v=3") {
		t.Fatalf("compact packet:\n%s", c)
	}
}
