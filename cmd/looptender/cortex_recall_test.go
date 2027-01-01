//go:build darwin || linux

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/cortexrecall"
)

func recallFixture(t *testing.T) (*fixture, string, string) {
	t.Helper()
	f := newFixture(t)
	private, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, private)
	memDir := filepath.Join(private, "example-project-memory")
	write := func(rel, body string) {
		p := filepath.Join(memDir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("MEMORY.md", "- [Release hold](release-hold.md) — owner holds the example release\n")
	write("release-hold.md", "---\nname: release-hold\ndescription: Owner holds the example-app release\nmetadata:\n  type: project\n---\nOwner said: hold the release.\n")
	write("coordinator/DECISIONS.md", "2030-01-03 owner: the release may go after the docs page merges.\n")
	write(".hidden/secret.md", "release HIDDEN_NEVER_RECALLED\n")
	write("big.md", "release "+strings.Repeat("x", cortexrecall.MaxFileBytes)+"\n")
	outside := filepath.Join(private, "outside.md")
	if err := os.WriteFile(outside, []byte("release OUTSIDE_NEVER_RECALLED\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(memDir, "linked.md")); err != nil {
		t.Fatal(err)
	}
	return f, memDir, outside
}

func TestCortexRecallReadsOnlyTheMemoryDirectory(t *testing.T) {
	f, memDir, _ := recallFixture(t)
	if code, out, _ := f.run("cortex", "recall"); code != 1 || strings.TrimSpace(out) != `{"code":"memory_dir_not_named"}` {
		t.Fatalf("unnamed: %d %q", code, out)
	}
	if code, _, errs := f.run("memory-dir", "set", "--path", memDir); code != exitOK {
		t.Fatalf("set: %s", errs)
	}
	before := recallTreeStamp(t, memDir)
	code, out, errs := f.run("cortex", "recall", "--query", "release hold")
	if code != exitOK {
		t.Fatalf("recall %d: %s %s", code, out, errs)
	}
	var r cortexrecall.Result
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Records) == 0 || r.Records[0].Path != "release-hold.md" || r.SkippedFiles != 1 {
		t.Fatalf("result = %+v", r)
	}
	for _, leak := range []string{"HIDDEN_NEVER_RECALLED", "OUTSIDE_NEVER_RECALLED", memDir} {
		if strings.Contains(out, leak) {
			t.Fatalf("recall output contains %q", leak)
		}
	}
	if !strings.Contains(out, "coordinator/DECISIONS.md") {
		t.Fatal("nested record not recalled")
	}
	code, out, _ = f.run("cortex", "recall")
	if code != exitOK || !strings.Contains(out, `"path":"MEMORY.md"`) || strings.Index(out, "MEMORY.md") > strings.Index(out, "release-hold.md") {
		t.Fatalf("digest %d %q", code, out)
	}
	if after := recallTreeStamp(t, memDir); after != before {
		t.Fatal("recall changed the memory directory")
	}
	if code, out, _ := f.run("cortex", "recall", "--max-bytes", "10"); code != 1 || !strings.Contains(out, "invalid_max_bytes") {
		t.Fatalf("tiny budget: %d %q", code, out)
	}
}

func TestCortexRecallMCPServesOneReadOnlyTool(t *testing.T) {
	f, memDir, _ := recallFixture(t)
	if code, _, errs := f.run("memory-dir", "set", "--path", memDir); code != exitOK {
		t.Fatalf("set: %s", errs)
	}
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"cortex_recall","arguments":{"query":"release"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"cortex_recall","arguments":{"path":"/etc/passwd"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"other_tool"}}`,
		`{"jsonrpc":"2.0","id":6,"method":"resources/list"}`,
		`not json`,
	}, "\n") + "\n"
	previous := cortexRecallStdin
	cortexRecallStdin = strings.NewReader(in)
	t.Cleanup(func() { cortexRecallStdin = previous })
	code, out, errs := f.run("cortex", "recall", "--mcp")
	if code != exitOK {
		t.Fatalf("serve %d: %s", code, errs)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 7 {
		t.Fatalf("want 7 replies (no reply to a notification), got %d:\n%s", len(lines), out)
	}
	var list struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				Annotations map[string]any `json:"annotations"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &list); err != nil || len(list.Result.Tools) != 1 || list.Result.Tools[0].Name != "cortex_recall" || list.Result.Tools[0].Annotations["readOnlyHint"] != true {
		t.Fatalf("tools/list = %s", lines[1])
	}
	var call struct {
		Result struct {
			Content []struct{ Text string } `json:"content"`
			IsError bool                    `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &call); err != nil || call.Result.IsError || !strings.Contains(call.Result.Content[0].Text, "release-hold.md") || !strings.Contains(call.Result.Content[0].Text, `"oversizedPaths":["big.md"]`) {
		t.Fatalf("tools/call = %s", lines[2])
	}
	for i, want := range []string{`"code":-32602`, `"code":-32602`, `"code":-32601`, `"code":-32700`} {
		if !strings.Contains(lines[3+i], want) {
			t.Errorf("reply %d = %s, want %s", 4+i, lines[3+i], want)
		}
	}
	if strings.Contains(out, "OUTSIDE_NEVER_RECALLED") || strings.Contains(out, memDir) {
		t.Fatal("MCP output leaked")
	}
}

func recallTreeStamp(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		b.WriteString(p + " " + info.ModTime().String() + " " + info.Mode().String() + "\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestCortexRecallMCPNegotiatesProtocolVersion(t *testing.T) {
	f, memDir, _ := recallFixture(t)
	if code, _, errs := f.run("memory-dir", "set", "--path", memDir); code != exitOK {
		t.Fatalf("set: %s", errs)
	}
	for _, c := range []struct{ asked, want string }{
		{"2024-11-05", "2024-11-05"},
		{"2025-03-26", "2025-03-26"},
		{"2099-01-01", cortexRecallMCPLatest},
		{"", cortexRecallMCPLatest},
	} {
		previous := cortexRecallStdin
		cortexRecallStdin = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"` + c.asked + `"}}` + "\n")
		code, out, _ := f.run("cortex", "recall", "--mcp")
		cortexRecallStdin = previous
		var r struct {
			Result struct {
				ProtocolVersion string `json:"protocolVersion"`
			} `json:"result"`
		}
		if code != exitOK || json.Unmarshal([]byte(out), &r) != nil || r.Result.ProtocolVersion != c.want {
			t.Errorf("asked %q: got %q (%d)", c.asked, out, code)
		}
	}
}

func TestCortexRecallNamesOnlyOversizedMarkdown(t *testing.T) {
	f, dir, _ := recallFixture(t)
	if code, _, errs := f.run("memory-dir", "set", "--path", dir); code != exitOK {
		t.Fatal(errs)
	}
	large := make([]byte, cortexrecall.MaxFileBytes+1)
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(".private.md", large)
	write("small.md", []byte("release"))
	write("exact.md", large[:cortexrecall.MaxFileBytes])
	if err := os.Symlink(filepath.Join(dir, "big.md"), filepath.Join(dir, "alias.md")); err != nil {
		t.Fatal(err)
	}
	check := func(want string, more int, args ...string) {
		t.Helper()
		code, out, errs := f.run(append([]string{"cortex", "recall"}, args...)...)
		var result cortexrecall.Result
		if code != exitOK || json.Unmarshal([]byte(out), &result) != nil {
			t.Fatalf("recall %d: %s %s", code, errs, out)
		}
		if strings.Join(result.OversizedPaths, ",") != want || result.OversizedMore != more ||
			result.SkippedFiles != len(result.OversizedPaths)+more || result.OversizedNotice != "These files exceeded 256 KiB and were not searched, so search them directly." {
			t.Fatalf("paths %v, more %d, skipped %d, notice %q", result.OversizedPaths, result.OversizedMore, result.SkippedFiles, result.OversizedNotice)
		}
	}
	check("big.md", 0, "--query", "release")
	for _, name := range []string{"z", "y", "x", "w", "v", "u", "t", "s"} {
		write("coordinator/"+name+".md", large)
	}
	write("coordinator-a.md", large)
	check("big.md,coordinator-a.md,coordinator/s.md,coordinator/t.md,coordinator/u.md,coordinator/v.md,coordinator/w.md,coordinator/x.md", 2)
}
