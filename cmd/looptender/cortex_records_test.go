package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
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
