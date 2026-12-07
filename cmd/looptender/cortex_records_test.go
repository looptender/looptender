package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/cortexrecords"
)

func recordsRun(args ...string) (int, string, string) {
	var out, err bytes.Buffer
	code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &err}, append([]string{"records"}, args...))
	return code, out.String(), err.String()
}
func recordsInput(t *testing.T, content string) string {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native no-follow reader supported on Darwin/Linux only")
	}
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(dir, "fictional-secret-file 界.md")
	if e = os.WriteFile(p, []byte(content), 0600); e != nil {
		t.Fatal(e)
	}
	return p
}
func TestCortexRecordsPrivacyAndHandoff(t *testing.T) {
	raw, e := os.ReadFile("../../internal/cortexrecords/testdata/conflict.md")
	if e != nil {
		t.Fatal(e)
	}
	content := strings.ReplaceAll(string(raw), "example", "fictional-secret")
	p := recordsInput(t, content)
	before, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	for _, flags := range [][]string{nil, {"--json"}, {"--private"}, {"--private", "--json"}, {"--private", "--format", "handoff"}, {"--private", "--format", "handoff", "--json"}} {
		args := append([]string{"--file", p}, flags...)
		code, out, stderr := recordsRun(args...)
		if code != 0 || stderr != "" {
			t.Fatalf("failed %v: %d %s", flags, code, stderr)
		}
		private := false
		for _, f := range flags {
			private = private || f == "--private"
		}
		if !private && strings.Contains(out, "fictional-secret") {
			t.Fatal("default leak")
		}
		if private {
			for _, s := range []string{"Service is in the east", "Service is in the west", "https://fictional-secret.com/east", "https://fictional-secret.com/west"} {
				if !strings.Contains(out, s) {
					t.Fatal("private source lost", s)
				}
			}
		}
		if strings.Contains(out, p) || strings.Contains(out, "fictional-secret-file") {
			t.Fatal("filename leak")
		}
		if len(flags) > 0 && flags[len(flags)-1] == "--json" && !json.Valid([]byte(out)) {
			t.Fatal("invalid JSON")
		}
	}
	after, e := os.ReadFile(p)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("input modified")
	}
	code, out, stderr := recordsRun("--file", p, "--format", "handoff")
	if code == 0 || out != "" || !strings.Contains(stderr, "private_required") {
		t.Fatal("missing privacy gate")
	}
}
func TestCortexRecordsRefusalPrivacy(t *testing.T) {
	p := recordsInput(t, "```cortex-record\n{\"fictional-secret-key\":\"fictional-secret-value\"}\n```\n")
	for _, args := range [][]string{
		{"--file", p}, {"--file", p, "--json"},
		{"--file", p + "-absent.md", "--json"},
		{"--fictional-secret-flag=fictional-secret-value", "--private"},
		{"--file", p, "--format", "fictional-secret-format"},
		{"--file", p, "fictional-secret-positional"},
		{"--file", p, "--private=fictional-secret-boolean"},
		{"--file", "relative-fictional-secret.md"},
		{"--file", p, "--file", p},
	} {
		code, out, stderr := recordsRun(args...)
		if code == 0 || strings.Contains(out+stderr, "fictional-secret") {
			t.Fatalf("unsafe failure: %d %s %s", code, out, stderr)
		}
	}
}
func TestCortexRecordsPlainAndUnsupported(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		if b, e := readCortexRecordFile("/fictional.md", 10); e == nil || b != nil {
			t.Fatal("unsupported read")
		}
		return
	}
	p := recordsInput(t, "# Ordinary Markdown\nNo record annotations.\n")
	code, out, stderr := recordsRun("--file", p, "--json")
	if code != 0 || stderr != "" || !strings.Contains(out, `"recordCount": 0`) || !strings.Contains(out, `"plainMarkdownFiles": 1`) {
		t.Fatal("plain input not honest", out, stderr)
	}
}

type cortexShortWriter struct{ calls int }

func (w *cortexShortWriter) Write(b []byte) (int, error) {
	w.calls++
	return len(b) / 2, io.ErrShortWrite
}
func TestCortexRecordsOutputFailure(t *testing.T) {
	p := recordsInput(t, "plain")
	for _, flags := range [][]string{nil, {"--json"}, {"--private", "--format", "handoff"}} {
		w := &cortexShortWriter{}
		var errs bytes.Buffer
		code := cortexRecordsCommand(env{stdout: w, stderr: &errs}, append([]string{"--file", p}, flags...))
		if code == 0 || w.calls != 1 {
			t.Fatal("short output retry/success")
		}
	}
}

func TestCortexRecordsScopePacket(t *testing.T) {
	raw, e := os.ReadFile("../../internal/cortexrecords/testdata/conflict.md")
	if e != nil {
		t.Fatal(e)
	}
	var parsed struct {
		Records []struct {
			Scope string `json:"scope"`
		} `json:"records"`
	}
	p := recordsInput(t, string(raw))
	_, all, _ := recordsRun("--file", p, "--private", "--json")
	if e = json.Unmarshal([]byte(all), &parsed); e != nil {
		t.Fatal(e)
	}
	scope := parsed.Records[0].Scope
	args := []string{"--file", p, "--private", "--format", "packet", "--scope", scope}
	for _, jsonFlag := range []bool{false, true} {
		flags := append([]string(nil), args...)
		if jsonFlag {
			flags = append(flags, "--json")
		}
		code, out, err := recordsRun(flags...)
		if code != 0 || err != "" || !strings.Contains(out, "Service is in the east") || !strings.Contains(out, "Service is in the west") || strings.Contains(out, p) {
			t.Fatal("packet lost sources/privacy", code, err)
		}
		if jsonFlag && !json.Valid([]byte(out)) {
			t.Fatal("invalid packet JSON")
		}
		w := &cortexShortWriter{}
		var stderr bytes.Buffer
		if code = cortexRecordsCommand(env{stdout: w, stderr: &stderr}, flags); code == 0 || w.calls != 1 {
			t.Fatal("writer failure retried")
		}
		code, out, err = recordsRun(append(flags, "--max-bytes", "1")...)
		if code == 0 || strings.Contains(out+err, scope) || strings.Contains(out, "Service") {
			t.Fatal("overflow leaked content")
		}
	}
	for _, flags := range [][]string{
		{"--format", "packet", "--scope", scope},
		{"--format", "packet", "--private", "--scope", "fictional-secret"},
		{"--format", "packet", "--private", "--scope", scope, "--scope", scope},
		{"--format", "packet", "--private", "--scope", ""},
		{"--format", "packet", "--private", "--max-bytes", "fictional-secret"},
		{"--scope", "fictional-secret"}, {"--max-bytes", "1"},
	} {
		code, out, err := recordsRun(append([]string{"--file", p}, flags...)...)
		if code == 0 || strings.Contains(out+err, "fictional-secret") || strings.Contains(out+err, scope) {
			t.Fatal("unsafe flag failure")
		}
	}

	code, compact, stderr := recordsRun("--file", p, "--private", "--format", "packet-compact", "--scope", scope)
	_, packet, _ := recordsRun(args...)
	decoded, derr := cortexrecords.DecodeCompactPacket([]byte(compact))
	if code != 0 || stderr != "" || derr != nil || string(decoded) != packet || strings.Contains(compact, p) || len(compact) >= len(packet) {
		t.Fatal("compact packet", code, stderr, derr)
	}
	for _, flags := range [][]string{
		{"--format", "packet-compact", "--scope", scope},
		{"--format", "packet-compact", "--private", "--json", "--scope", scope},
		{"--format", "packet-compact", "--private", "--scope", scope, "--max-bytes", "1"},
		{"--format", "packet-compact", "--private", "--scope", "fictional-secret"},
	} {
		code, out, err := recordsRun(append([]string{"--file", p}, flags...)...)
		if code == 0 || strings.Contains(out+err, "fictional-secret") || strings.Contains(out, "Service") {
			t.Fatal("compact flag failure", flags)
		}
	}
}

func TestCortexRecordsFeedbackLifecycleAndPrivacy(t *testing.T) {
	raw, err := os.ReadFile("../../internal/cortexrecords/testdata/feedback.md")
	if err != nil {
		t.Fatal(err)
	}
	p := recordsInput(t, string(raw))
	for _, flags := range [][]string{{}, {"--json"}, {"--private", "--format", "feedback"}, {"--private", "--format", "feedback", "--json"}} {
		code, out, stderr := recordsRun(append([]string{"--file", p}, flags...)...)
		if code != 0 || stderr != "" {
			t.Fatalf("%v: %d %s", flags, code, stderr)
		}
		private := len(flags) > 1
		if !private && (strings.Contains(out, "proposal-v1") || strings.Contains(out, "sha256:") || strings.Contains(out, "accepted")) {
			t.Fatal("private feedback leaked")
		}
		if private {
			for _, value := range []string{`"status": "accepted"`, `"runtimeAuthority": "none"`, `"proposalBinding"`, `"evaluationBinding"`, `"baseline"`, `"candidate"`} {
				if !strings.Contains(out, value) {
					t.Fatalf("lost %s", value)
				}
			}
			if strings.Contains(out, p) {
				t.Fatal("path leaked")
			}
			code2, out2, _ := recordsRun(append([]string{"--file", p}, flags...)...)
			if code2 != 0 || out2 != out {
				t.Fatal("inspection not deterministic")
			}
		}
	}
	code, out, stderr := recordsRun("--file", p, "--format", "feedback")
	if code != exitUsage || out != "" || !strings.Contains(stderr, "private_required") {
		t.Fatal("privacy gate missing")
	}
	after, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(raw, after) {
		t.Fatal("inspection wrote source")
	}
}

func TestCortexRecordsFeedbackStaleAllModes(t *testing.T) {
	raw, err := os.ReadFile("../../internal/cortexrecords/testdata/feedback.md")
	if err != nil {
		t.Fatal(err)
	}
	stale := strings.Replace(string(raw), "Retain the project exception.", "Changed source revision.", 1)
	p := recordsInput(t, stale)
	for _, format := range []string{"summary", "handoff", "packet", "feedback"} {
		for _, private := range []bool{false, true} {
			if !private && format != "summary" {
				continue
			}
			args := []string{"--file", p, "--format", format, "--json"}
			if private {
				args = append(args, "--private")
			}
			if format == "packet" {
				args = append(args, "--scope", "example/project")
			}
			want := `{"code":"stale_feedback_binding","field":"feedback.proposalBinding"}`
			if private {
				want = `{"code":"stale_feedback_binding","recordId":"evaluation-1","field":"feedback.proposalBinding"}`
			}
			code, out, stderr := recordsRun(args...)
			if code != 1 || strings.TrimSpace(out) != want || stderr != "" {
				t.Fatalf("%s private=%v: %d %s %s", format, private, code, out, stderr)
			}
		}
	}
	if code, _, stderr := recordsRun("--file", p, "--format", "feedback", "--private"); code != 1 || strings.TrimSpace(stderr) != "cortex records: stale_feedback_binding (field feedback.proposalBinding, record evaluation-1)" {
		t.Fatalf("text private: %d %q", code, stderr)
	}
	if code, _, stderr := recordsRun("--file", p); code != 1 || strings.Contains(stderr, "evaluation-1") || !strings.Contains(stderr, "stale_feedback_binding") {
		t.Fatalf("text default leaked the record ID: %d %q", code, stderr)
	}
}

func TestCortexRecordsRefusalNamesRecordPrivately(t *testing.T) {
	raw, err := os.ReadFile("../../internal/cortexrecords/testdata/feedback.md")
	if err != nil {
		t.Fatal(err)
	}
	dangling := strings.Replace(string(raw), `"evaluationId": "evaluation-1"`, `"evaluationId": "evaluation-absent"`, 1)
	if dangling == string(raw) {
		t.Fatal("fixture changed: no evaluationId to retarget")
	}
	p := recordsInput(t, dangling)
	code, out, _ := recordsRun("--file", p, "--private", "--json", "--format", "feedback")
	if code != 1 || strings.TrimSpace(out) != `{"code":"dangling_reference","recordId":"review-1","field":"feedback.evaluationId"}` {
		t.Fatalf("dangling: %d %s", code, out)
	}
	code, out, _ = recordsRun("--file", p, "--json")
	if code != 1 || strings.TrimSpace(out) != `{"code":"dangling_reference","field":"feedback.evaluationId"}` {
		t.Fatalf("dangling default: %d %s", code, out)
	}
	p = recordsInput(t, "```cortex-record\n{not json\n```\n")
	code, out, _ = recordsRun("--file", p, "--private", "--json")
	if code != 1 || strings.Contains(out, "recordId") {
		t.Fatalf("malformed: %d %s", code, out)
	}
}

func TestCortexRecordsRefusalNamesTheField(t *testing.T) {
	p := recordsInput(t, "```cortex-record\n"+`{"schemaVersion":1,"id":"example-bad-kind","kind":"fact","scope":"example/project","claim":"Fictional claim.","status":"active","observedAt":"2030-01-01T00:00:00Z","provenance":{"kind":"owner_said_so","sourceRef":"example-ledger"}}`+"\n```\n")
	code, out, _ := recordsRun("--file", p, "--json")
	if code != 1 || strings.TrimSpace(out) != `{"code":"invalid_field","field":"provenance.kind"}` {
		t.Fatalf("json: %d %s", code, out)
	}
	code, out, _ = recordsRun("--file", p, "--json", "--private")
	if code != 1 || strings.TrimSpace(out) != `{"code":"invalid_field","recordId":"example-bad-kind","field":"provenance.kind"}` {
		t.Fatalf("json private: %d %s", code, out)
	}
	code, _, stderr := recordsRun("--file", p)
	if code != 1 || strings.TrimSpace(stderr) != "cortex records: invalid_field (field provenance.kind)" || strings.Contains(stderr, "owner_said_so") {
		t.Fatalf("text: %d %q", code, stderr)
	}
}

func TestCortexRecordsPacketOmittedOpen(t *testing.T) {
	rec := func(id, kind, scope, status, claim string) string {
		return "```cortex-record\n{\"schemaVersion\":1,\"id\":\"" + id + "\",\"kind\":\"" + kind + "\",\"scope\":\"" + scope + "\",\"claim\":\"" + claim + "\",\"status\":\"" + status + "\",\"observedAt\":\"2026-01-01T00:00:00Z\",\"provenance\":{\"kind\":\"agent_claim\",\"sourceRef\":\"example-ledger\"}}\n```\n"
	}
	p := recordsInput(t, rec("w-0412", "work_artifact", "example/shelf-loads", "active", "Close the estimator item.")+
		rec("obl-ops-estimator", "lane_obligation", "example/ops", "active", "fictional-secret ack before closing the estimator item")+
		rec("obl-ops-done", "lane_obligation", "example/ops", "resolved", "fictional-secret finished obligation"))
	code, out, errOut := recordsRun("--file", p, "--private", "--format", "packet", "--scope", "example/shelf-loads", "--json")
	var packet struct {
		OmittedOpen []map[string]string `json:"omittedOpen"`
	}
	if code != 0 || errOut != "" || json.Unmarshal([]byte(out), &packet) != nil {
		t.Fatalf("packet refused: %d %q", code, errOut)
	}
	want := []map[string]string{{"id": "obl-ops-estimator", "kind": "lane_obligation", "scope": "example/ops", "claim": "fictional-secret ack before closing the estimator item", "whyOmitted": "scope_not_requested"}}
	if !reflect.DeepEqual(packet.OmittedOpen, want) || strings.Contains(out, "obl-ops-done") || strings.Contains(out, "omittedIds") {
		t.Fatalf("omittedOpen = %v", packet.OmittedOpen)
	}
	for _, flags := range [][]string{
		{"--format", "packet", "--scope", "example/shelf-loads"},
		{"--format", "packet", "--scope", "example/shelf-loads", "--json"},
		{"--format", "packet", "--private", "--scope", "example/shelf-loads", "--max-bytes", "1"},
	} {
		code, out, errOut = recordsRun(append([]string{"--file", p}, flags...)...)
		if code == 0 || strings.Contains(out+errOut, "fictional-secret") || strings.Contains(out+errOut, "obl-ops") {
			t.Fatalf("refusal leaked omitted content: %q %q", out, errOut)
		}
	}
}

func TestCortexRecordsPacketLargeWorkFile(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Fictional work ledger\n\n")
	rec := func(id, scope, status string) {
		fmt.Fprintf(&b, "```cortex-record\n{\"schemaVersion\":1,\"id\":%q,\"kind\":\"work_artifact\",\"scope\":%q,\"claim\":\"Fictional item %s.\",\"status\":%q,\"observedAt\":\"2026-01-01T00:00:00Z\",\"provenance\":{\"kind\":\"agent_claim\",\"sourceRef\":\"example-ledger\"}}\n```\n\n", id, scope, id, status)
	}
	for i := 0; i < 300; i++ {
		rec(fmt.Sprintf("w-%04d", i), "example/history", "resolved")
	}
	for i := 0; i < 5; i++ {
		rec(fmt.Sprintf("w-open-%d", i), "example/shelf-loads", "active")
	}
	p := recordsInput(t, b.String())
	code, out, errOut := recordsRun("--file", p, "--private", "--format", "packet", "--scope", "example/shelf-loads", "--json")
	var packet struct {
		IncludedIDs []string          `json:"includedIds"`
		OmittedOpen []json.RawMessage `json:"omittedOpen"`
	}
	if code != 0 || errOut != "" || json.Unmarshal([]byte(out), &packet) != nil || len(packet.IncludedIDs) != 5 || packet.OmittedOpen == nil || len(packet.OmittedOpen) != 0 {
		t.Fatalf("large work file refused: code %d out %.200q err %q", code, out, errOut)
	}
	code, out, errOut = recordsRun("--file", p, "--private", "--format", "packet", "--scope", "example/history", "--json")
	if code != 1 || strings.TrimSpace(out) != `{"code":"record_bound_exceeded"}` || errOut != "" {
		t.Fatalf("want record_bound_exceeded: code %d out %q err %q", code, out, errOut)
	}
}
