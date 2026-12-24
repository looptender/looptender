//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/cortexusage"
)

func TestCortexIndexProposeReadsTheUsageLogAndWritesNothing(t *testing.T) {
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
	now := time.Date(2030, 6, 30, 12, 0, 0, 0, time.UTC)
	run := func(args ...string) (int, string, string) {
		t.Helper()
		var out, errBuf bytes.Buffer
		code := cortexCommandWithClock(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, args, func() time.Time { return now })
		return code, out.String(), errBuf.String()
	}
	propose := func(args ...string) (int, string, string) {
		t.Helper()
		return run(append([]string{"index", "propose", "--slug", "example-svc"}, args...)...)
	}
	if code, _, errs := propose(); code != 1 || !strings.Contains(errs, "cortex index propose:") {
		t.Fatalf("unregistered project: %d %s", code, errs)
	}
	if code, _, errs := run("init", "--project", repo, "--slug", "example-svc"); code != exitOK {
		t.Fatalf("init: %d %s", code, errs)
	}
	proj, err := resolveCortexProject("", false, "example-svc", true)
	if err != nil {
		t.Fatal(err)
	}
	old := now.Add(-200 * 24 * time.Hour)
	for name, body := range map[string]string{
		"MEMORY.md":            "- [Glacier dashboard](glacier-dashboard.md) — where the glacier dashboard lives\n- [Quiet builds](quiet-builds.md) — run builds quietly\n",
		"glacier-dashboard.md": "---\nname: glacier-dashboard\ndescription: Where the glacier dashboard lives\nmetadata:\n  type: reference\n---\n\nAt https://glacier.example.com.\n",
		"quiet-builds.md":      "---\nname: quiet-builds\ndescription: Run builds quietly\nmetadata:\n  type: feedback\n---\n\nUse the quiet flag.\n",
		"harbour-map.md":       "---\nname: harbour-map\ndescription: Finding the harbour map tiles\nmetadata:\n  type: reference\n---\n\nTiles are in the example bucket.\n",
	} {
		p := filepath.Join(proj.MemoryDir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	before := dedupeMemoryStamp(t, root)
	if code, out, errs := propose(); code != exitOK || !strings.Contains(out, "no additions proposed: usage_log_off\nno removals proposed: usage_log_off\n") || !strings.Contains(out, "proposals=0") {
		t.Fatalf("log off: %d %s %s", code, out, errs)
	}
	if after := dedupeMemoryStamp(t, root); after != before {
		t.Fatal("a run with the log off changed a file")
	}

	usageDir := filepath.Join(proj.ProjectsBase, "example-svc", cortexusage.DirName)
	if err := cortexusage.WriteSettings(usageDir, true, now.Add(-85*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	appendEvent := func(ago int, session, kind string, ids ...string) {
		t.Helper()
		ev := cortexusage.Event{At: now.Add(-time.Duration(ago) * 24 * time.Hour), Session: session, Kind: kind, IDs: ids, Hits: len(ids)}
		if err := cortexusage.Append(usageDir, ev, cortexusage.DefaultLimits()); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 50; i++ {
		appendEvent(80-i, fmt.Sprintf("session-%02d", i), cortexusage.KindIndexRead)
	}
	for i := 0; i < 5; i++ {
		appendEvent(10, fmt.Sprintf("reader-%d", i), cortexusage.KindOpen, "harbour-map.md")
	}
	before = dedupeMemoryStamp(t, root)

	code, out, errs := propose()
	if code != exitOK || errs != "" {
		t.Fatalf("propose: %d %s", code, errs)
	}
	for _, want := range []string{
		"runtime_authority=none",
		"usage log recording=true first_event=2030-04-11 sessions=55 unread_lines=0",
		"index size bytes=139 lines=2 limit_bytes=25000 limit_lines=200 limit_source=claude_code state=ok",
		"index budget=60 proposals=2",
		"lines kept: not_marked_reference_or_fact=1",
		"proposal 1 promote\n  add one line\n    evidence: opened in 5 distinct sessions in the last 30 days",
		"proposal 2 demote\n  remove one line\n    evidence: not opened since 2030-04-",
		"add to the note's front matter: left_out_of_index: <short reason>",
		"limits of this evidence:",
		"nothing was written",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "notice:") {
		t.Fatalf("a small index has a size notice:\n%s", out)
	}
	for _, name := range []string{"harbour", "glacier", "quiet"} {
		if strings.Contains(out, name) {
			t.Fatalf("default output names a note:\n%s", out)
		}
	}

	_, out, _ = propose("--private")
	for _, want := range []string{
		"  add harbour-map.md\n  + - [Harbour map](harbour-map.md) — Finding the harbour map tiles\n",
		"  remove glacier-dashboard.md (index line 1)\n  - - [Glacier dashboard](glacier-dashboard.md) — where the glacier dashboard lives\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("private output lacks %q:\n%s", want, out)
		}
	}

	_, out, _ = propose("--budget", "2", "--json")
	var report struct {
		RuntimeAuthority string
		Proposals        []struct {
			Kind   string
			Add    struct{ Path string }
			Remove struct{ Path string }
		}
		Limits []string
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil || report.RuntimeAuthority != "none" || len(report.Proposals) != 1 || report.Proposals[0].Kind != "swap" || report.Proposals[0].Add.Path != "" || report.Proposals[0].Remove.Path != "" || len(report.Limits) == 0 {
		t.Fatalf("json: %v %s", err, out)
	}

	for _, args := range [][]string{{"--budget", "0"}, {"--project", repo}, {"extra"}, {"--propose"}} {
		if code, _, errs := propose(args...); code != exitUsage || !strings.Contains(errs, "invalid_arguments") {
			t.Fatalf("%v: %d %s", args, code, errs)
		}
	}
	if after := dedupeMemoryStamp(t, root); after != before {
		t.Fatal("a run changed a file")
	}
	if _, err := os.Lstat(filepath.Join(proj.MemoryDir, ".proposals")); !os.IsNotExist(err) {
		t.Fatalf("proposals directory: %v", err)
	}

	full := strings.Repeat("- [Site](https://example.com/site)\n", 200)
	if err := os.WriteFile(filepath.Join(proj.MemoryDir, "MEMORY.md"), []byte(full), 0o600); err != nil {
		t.Fatal(err)
	}
	_, out, _ = propose("--budget", "300")
	for _, want := range []string{
		"  notice: after this change, the index is over Claude Code's load limit for MEMORY.md (200 lines or 25000 bytes, whichever comes first): it has 201 lines",
		"\nnotice: after every addition above, with no separate removal, the index is over",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}

	if err := os.Remove(filepath.Join(proj.MemoryDir, "MEMORY.md")); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := propose(); code != 1 || !strings.Contains(errs, "index_unavailable") {
		t.Fatalf("no index: %d %s", code, errs)
	}
}
