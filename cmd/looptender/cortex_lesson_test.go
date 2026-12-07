//go:build darwin || linux

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/cortexlesson"
)

const exampleLessonProbes = `{"v":1,"positive":["release hold owner","tag the example release"],"negative":["rename invoice template header","fix flaky ci test"]}`

const exampleLesson = "---\nname: example-release-tag-wait\ndescription: Before tagging the example release, wait for the owner's word\nmetadata:\n  type: feedback\n---\n\nBefore you tag or publish the example release, wait for the owner's word.\n\n```cortex-record\n{\"schemaVersion\": 1, \"id\": \"example-release-tag-wait\", \"kind\": \"person_decision\", \"scope\": \"example/release\", \"claim\": \"When tagging the example release, wait for the owner's word first.\", \"status\": \"active\", \"observedAt\": \"2030-01-02T00:00:00Z\", \"provenance\": {\"kind\": \"recorded_person_statement\", \"sourceRef\": \"example-chat-3\", \"verbatimStatement\": \"wait for me before you tag\"}}\n```\n"

func lessonContentStamp(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString(recallTreeStamp(t, root))
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || !info.Mode().IsRegular() {
			return err
		}
		data, rerr := os.ReadFile(p)
		b.WriteString(p)
		b.Write(data)
		return rerr
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestCortexLessonProbe(t *testing.T) {
	f, memDir, _ := recallFixture(t)
	if code, out, _ := f.run("cortex", "lesson", "probe", "--proposal", "example-release-tag-wait"); code != 1 || strings.TrimSpace(out) != `{"code":"memory_dir_not_named"}` {
		t.Fatalf("unnamed: %d %q", code, out)
	}
	if code, _, errs := f.run("memory-dir", "set", "--path", memDir); code != exitOK {
		t.Fatalf("set: %s", errs)
	}
	if code, out, _ := f.run("cortex", "lesson", "probe", "--proposal", "example-release-tag-wait"); code != 1 || strings.TrimSpace(out) != `{"code":"proposal_unreadable"}` {
		t.Fatalf("missing proposal: %d %q", code, out)
	}
	if code, out, _ := f.run("cortex", "lesson", "probe", "--proposal", "../escape"); code != 1 || strings.TrimSpace(out) != `{"code":"invalid_proposal_name"}` {
		t.Fatalf("bad name: %d %q", code, out)
	}
	proposals := filepath.Join(memDir, ".proposals")
	if err := os.MkdirAll(proposals, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proposals, "example-release-tag-wait.md"), []byte(exampleLesson), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proposals, "example-release-tag-wait.probes.json"), []byte(exampleLessonProbes), 0o600); err != nil {
		t.Fatal(err)
	}
	before := lessonContentStamp(t, memDir)
	code, out, errs := f.run("cortex", "lesson", "probe", "--proposal", "example-release-tag-wait")
	if after := lessonContentStamp(t, memDir); after != before {
		t.Fatal("memory directory changed")
	}
	var r cortexlesson.Result
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("%v: %q %s", err, out, errs)
	}
	if code != exitOK || !r.Pass || r.Candidate != "example-release-tag-wait.md" || r.RecordID != "example-release-tag-wait" {
		t.Fatalf("probe %d: %+v", code, r)
	}
	if strings.Contains(out, memDir) {
		t.Fatal("output names the memory directory")
	}
	if code, out, _ := f.run("cortex", "recall", "--query", "tag the example release"); code != exitOK || strings.Contains(out, ".proposals") {
		t.Fatalf("recall found a proposal: %d %q", code, out)
	}
}

func TestCortexLessonProbeMCPMatchesTheCommand(t *testing.T) {
	f, memDir, _ := recallFixture(t)
	if code, _, errs := f.run("memory-dir", "set", "--path", memDir); code != exitOK {
		t.Fatalf("set: %s", errs)
	}
	proposals := filepath.Join(memDir, ".proposals")
	if err := os.MkdirAll(proposals, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proposals, "example-release-tag-wait.md"), []byte(exampleLesson), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proposals, "example-release-tag-wait.probes.json"), []byte(exampleLessonProbes), 0o600); err != nil {
		t.Fatal(err)
	}
	_, cliOut, _ := f.run("cortex", "lesson", "probe", "--proposal", "example-release-tag-wait")
	before := lessonContentStamp(t, memDir)
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"cortex_lesson_probe","arguments":{"proposal":"example-release-tag-wait"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"cortex_lesson_probe","arguments":{"proposal":"example-release-tag-wait","path":"/etc/passwd"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"cortex_lesson_probe","arguments":{"proposal":"../escape"}}}`,
	}, "\n") + "\n"
	previous := cortexLessonStdin
	cortexLessonStdin = strings.NewReader(in)
	t.Cleanup(func() { cortexLessonStdin = previous })
	code, out, errs := f.run("cortex", "lesson", "probe", "--mcp")
	if code != exitOK {
		t.Fatalf("serve %d: %s", code, errs)
	}
	if lessonContentStamp(t, memDir) != before {
		t.Fatal("memory directory changed")
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 5 {
		t.Fatalf("want 5 replies, got %d:\n%s", len(lines), out)
	}
	var list struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				Annotations map[string]any `json:"annotations"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &list); err != nil || len(list.Result.Tools) != 1 || list.Result.Tools[0].Name != "cortex_lesson_probe" || list.Result.Tools[0].Annotations["readOnlyHint"] != true {
		t.Fatalf("tools/list = %s", lines[1])
	}
	type callReply struct {
		Result struct {
			Content []struct{ Text string } `json:"content"`
			IsError bool                    `json:"isError"`
		} `json:"result"`
	}
	var call callReply
	if err := json.Unmarshal([]byte(lines[2]), &call); err != nil || call.Result.IsError || len(call.Result.Content) != 1 || call.Result.Content[0].Text != strings.TrimSpace(cliOut) {
		t.Fatalf("tools/call = %s\ncli = %s", lines[2], cliOut)
	}
	if !strings.Contains(lines[3], `"code":-32602`) {
		t.Fatalf("unknown argument reply = %s", lines[3])
	}
	var refused callReply
	if err := json.Unmarshal([]byte(lines[4]), &refused); err != nil || !refused.Result.IsError || refused.Result.Content[0].Text != `{"code":"invalid_proposal_name"}` {
		t.Fatalf("bad name reply = %s", lines[4])
	}
	if strings.Contains(out, memDir) {
		t.Fatal("MCP output names the memory directory")
	}
}
