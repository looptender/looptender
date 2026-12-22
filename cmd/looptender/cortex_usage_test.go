package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/cortexusage"
)

func TestCortexUsageOptInHookAndReport(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	t.Chdir(root)
	repo := filepath.Join(root, "workspace", "example-svc")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	run := func(stdin string, args ...string) (int, string, string) {
		t.Helper()
		var out, errBuf bytes.Buffer
		cortexUsageStdin = strings.NewReader(stdin)
		t.Cleanup(func() { cortexUsageStdin = os.Stdin })
		code := cortexCommandWithClock(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, args, func() time.Time { return now })
		return code, out.String(), errBuf.String()
	}
	if code, _, errOut := run("", "init", "--project", repo, "--slug", "example-svc"); code != exitOK {
		t.Fatalf("cortex init: %d %s", code, errOut)
	}
	proj, err := resolveCortexProject("", false, "example-svc", true)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"MEMORY.md": "# Index\n", "release.md": "---\nname: release\n---\nSteps.\n", "stale.md": "Old.\n"} {
		if err := os.WriteFile(filepath.Join(proj.MemoryDir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	usageDir := filepath.Join(proj.ProjectsBase, "example-svc", cortexusage.DirName)
	logPath := filepath.Join(usageDir, cortexusage.LogFileName)

	indexRead := `{"session_id":"s-1","hook_event_name":"PostToolUse","tool_name":"Read","tool_input":{"file_path":"` + filepath.ToSlash(filepath.Join(proj.MemoryDir, "MEMORY.md")) + `"}}`
	if code, out, errOut := run(indexRead, "usage", "hook", "--slug", "example-svc"); code != exitOK || out != "" || errOut != "" {
		t.Fatalf("hook before opt-in: %d %q %q", code, out, errOut)
	}
	if _, err := os.Lstat(logPath); !os.IsNotExist(err) {
		t.Fatal("hook wrote a log without opt-in")
	}

	if code, out, errOut := run("", "usage", "enable", "--slug", "example-svc", "--json"); code != exitOK || !strings.Contains(out, `"enabled": true`) {
		t.Fatalf("enable: %d %s %s", code, out, errOut)
	}
	zeroHit := `{"session_id":"s-2","hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{"command":"bb thread messages thr_example_b"},"tool_response":{"stdout":"..."}}`
	recall := `{"session_id":"s-2","hook_event_name":"PostToolUse","tool_name":"mcp__looptender-cortex__cortex_recall","tool_input":{"query":"fictional billing owner"},"tool_response":[{"type":"text","text":"{\"recallVersion\":1,\"query\":\"fictional billing owner\",\"matchedFiles\":0,\"records\":[]}"}]}`
	for _, p := range []string{indexRead, zeroHit, recall, "not json", ""} {
		if code, out, _ := run(p, "usage", "hook", "--slug", "example-svc"); code != exitOK || out != "" {
			t.Fatalf("hook: %d %q", code, out)
		}
	}
	if code, _, _ := run(indexRead, "usage", "hook", "--slug", "no-such-project"); code != exitOK {
		t.Fatal("hook for an unknown project must not fail the host")
	}
	fi, err := os.Stat(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("log mode %v", fi.Mode().Perm())
	}
	raw, _ := os.ReadFile(logPath)
	if strings.Contains(string(raw), "s-1") || strings.Count(string(raw), "\n") != 3 {
		t.Fatalf("log contents:\n%s", raw)
	}

	code, out, errOut := run("", "usage", "report", "--json")
	if code != exitOK {
		t.Fatalf("report: %d %s", code, errOut)
	}
	if strings.Contains(out, "fictional billing owner") {
		t.Fatal("report shows query text without --private")
	}
	var doc cortexUsageReportDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil || len(doc.Projects) != 1 {
		t.Fatalf("report json: %v %s", err, out)
	}
	r := doc.Projects[0].Report
	if r.Sessions.CortexFirst != 1 || r.Sessions.HistoryFirst != 1 || r.Recall.ZeroHit != 1 || strings.Join(r.NeverRetrieved.Records, ",") != "release.md,stale.md" {
		t.Fatalf("report %+v", r)
	}

	code, out, _ = run("", "usage", "report", "--slug", "example-svc", "--private")
	if code != exitOK || !strings.Contains(out, `"fictional billing owner"`) || !strings.Contains(out, "history first 1") {
		t.Fatalf("private text report:\n%s", out)
	}
	code, out, _ = run("", "usage", "report")
	if code != exitOK || strings.Contains(out, "fictional billing owner") || !strings.Contains(out, "add --private") {
		t.Fatalf("text report:\n%s", out)
	}

	if code, _, _ := run("", "usage", "disable", "--slug", "example-svc"); code != exitOK {
		t.Fatal("disable failed")
	}
	run(indexRead, "usage", "hook", "--slug", "example-svc")
	after, _ := os.ReadFile(logPath)
	if !bytes.Equal(raw, after) {
		t.Fatal("hook recorded after opt-out")
	}
}

func TestCortexUsageHookSettings(t *testing.T) {
	var out, errBuf bytes.Buffer
	e := env{ctx: context.Background(), stdout: &out, stderr: &errBuf}
	if code := cortexUsageCommand(e, []string{"hook-settings", "--slug", "example-svc"}, time.Now); code != exitOK {
		t.Fatalf("hook-settings: %d %s", code, errBuf.String())
	}
	var s struct {
		Hooks struct {
			PostToolUse []struct {
				Matcher string `json:"matcher"`
				Hooks   []struct {
					Type    string `json:"type"`
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"PostToolUse"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(out.Bytes(), &s); err != nil || len(s.Hooks.PostToolUse) != 1 {
		t.Fatalf("settings: %v %s", err, out.String())
	}
	h := s.Hooks.PostToolUse[0]
	if h.Matcher != "Read|Bash|mcp__.*__cortex_recall|mcp__.*__cortex_due" || h.Hooks[0].Command != "looptender cortex usage hook --slug example-svc 2>/dev/null || true" {
		t.Fatalf("hook %+v", h)
	}
	if code := cortexUsageCommand(e, []string{"hook-settings", "--slug", "Bad Slug"}, time.Now); code != exitUsage {
		t.Fatal("invalid slug accepted")
	}
}
