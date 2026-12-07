package cortexrecords

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func refusalField(t *testing.T, s string) (RefusalCode, string) {
	t.Helper()
	_, err := evaluateText(s)
	var r *RefusalError
	if !errors.As(err, &r) {
		t.Fatalf("not refused: %v", err)
	}
	return r.Code, r.Field
}

func TestInvalidFieldRefusalsNameTheField(t *testing.T) {
	b := basic()
	obligation := strings.Replace(b, `"kind":"fact"`, `"kind":"lane_obligation"`, 1)
	cases := []struct {
		name, s string
		code    RefusalCode
		field   string
	}{
		{"provenance kind", strings.Replace(b, `"agent_claim"`, `"authoritative_control"`, 1), RefusalInvalidField, "provenance.kind"},
		{"recorded by", strings.Replace(b, `"sourceRef":`, `"recordedBy":"fictional\nrecorder","sourceRef":`, 1), RefusalInvalidField, "provenance.recordedBy"},
		{"source ref missing", strings.Replace(b, `,"sourceRef":"fictional-secret-source"`, ``, 1), RefusalInvalidField, "provenance.sourceRef"},
		{"source ref empty", strings.Replace(b, `"fictional-secret-source"`, `""`, 1), RefusalInvalidField, "provenance.sourceRef"},
		{"provenance missing", strings.Replace(b, `,"provenance":{"kind":"agent_claim","sourceRef":"fictional-secret-source"}`, ``, 1), RefusalInvalidField, "provenance"},
		{"person without quote", strings.Replace(b, `"kind":"fact"`, `"kind":"person_decision"`, 1), RefusalMissingVerbatim, "provenance.verbatimStatement"},
		{"kind", strings.Replace(b, `"kind":"fact"`, `"kind":"rumour"`, 1), RefusalInvalidField, "kind"},
		{"status", strings.Replace(b, `"active"`, `"pending"`, 1), RefusalInvalidField, "status"},
		{"claim", strings.Replace(b, "fictional-secret-claim", strings.Repeat("a", MaxClaimBytes+1), 1), RefusalInvalidField, "claim"},
		{"claim not a string", strings.Replace(b, `"fictional-secret-claim"`, `7`, 1), RefusalInvalidField, "claim"},
		{"scope", strings.Replace(b, "fictional-secret-scope", "has space", 1), RefusalInvalidField, "scope"},
		{"observed at", strings.Replace(b, "2026-01-01T00:00:00Z", "2026-01-01", 1), RefusalInvalidField, "observedAt"},
		{"supersedes", strings.TrimSuffix(b, "}") + `,"supersedes":["has space"]}`, RefusalInvalidField, "supersedes"},
		{"verification kind", strings.TrimSuffix(b, "}") + `,"verification":{"kind":"vibes"}}`, RefusalInvalidField, "verification.kind"},
		{"verification ref", strings.TrimSuffix(b, "}") + `,"verification":{"kind":"test_run","ref":7}}`, RefusalInvalidField, "verification.ref"},
		{"fireOn on a fact", strings.TrimSuffix(b, "}") + `,"fireOn":{"wake":true}}`, RefusalInvalidField, "fireOn"},
		{"fireOn paths", strings.TrimSuffix(obligation, "}") + `,"fireOn":{"paths":"a.go"}}`, RefusalInvalidField, "fireOn.paths"},
		{"fireOn wake", strings.TrimSuffix(obligation, "}") + `,"fireOn":{"wake":"yes"}}`, RefusalInvalidField, "fireOn"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, field := refusalField(t, fence(c.s))
			if code != c.code || field != c.field {
				t.Fatalf("got %s %q, want %s %q", code, field, c.code, c.field)
			}
		})
	}
	if _, field := refusalField(t, fence(strings.Replace(b, `"id":`, `"ID":`, 1))); field != "" {
		t.Fatalf("an unknown key is named in the field: %q", field)
	}
}

func TestInvalidFeedbackRefusalsNameTheField(t *testing.T) {
	raw, err := os.ReadFile("testdata/feedback.md")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct{ name, old, new, field string }{
		{"stage", `"stage": "observation"`, `"stage": "musing"`, "feedback.stage"},
		{"coverage", `"coverage": "full"`, `"coverage": "most"`, "feedback.coverage"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := strings.Replace(string(raw), c.old, c.new, 1)
			if s == string(raw) {
				t.Fatal("fixture changed")
			}
			code, field := refusalField(t, s)
			if code != RefusalFeedback || field != c.field {
				t.Fatalf("got %s %q, want %s %q", code, field, RefusalFeedback, c.field)
			}
		})
	}
}
