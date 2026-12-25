package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/testpath"
)

var (
	checkTurnStart     = time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	checkTurnCommitted = "Understood. From now on I'll run the example docs check before every push."
	checkTurnPlain     = "The example-app build passed and the PR is open."
)

type checkTurnFixture struct {
	repo      string
	memoryDir string
}

func newCheckTurnFixture(t *testing.T) checkTurnFixture {
	t.Helper()
	setupCortexInitTestEnv(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	repo := filepath.Join(root, "workspace", "example-service")
	makeCortexTestRepo(t, repo)
	code, out, errOut := runCLIForCortexInitTest("cortex", "init", "--project", repo, "--slug", "example-svc", "--private", "--json")
	if code != exitOK {
		t.Fatalf("cortex init: %d %s", code, errOut)
	}
	var rep cortexInitReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil || rep.Canonical.Path == "" {
		t.Fatalf("cortex init report: %v %s", err, out)
	}
	note := filepath.Join(rep.Canonical.Path, "example-note.md")
	if err := os.WriteFile(note, []byte("---\nname: example-note\n---\nFictional note.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return checkTurnFixture{repo: repo, memoryDir: rep.Canonical.Path}
}

func (f checkTurnFixture) touch(t *testing.T, at time.Time) {
	t.Helper()
	if err := os.Chtimes(filepath.Join(f.memoryDir, "example-note.md"), at, at); err != nil {
		t.Fatal(err)
	}
}

func checkTurnLine(t *testing.T, entry map[string]any) string {
	t.Helper()
	b, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeCheckTurnTranscript(t *testing.T, reply string, extra ...string) string {
	t.Helper()
	return writeCheckTurnTranscriptFrom(t, "Please keep the docs check in mind.", reply, extra...)
}

func writeCheckTurnTranscriptFrom(t *testing.T, person, reply string, extra ...string) string {
	t.Helper()
	ts := func(d time.Duration) string { return checkTurnStart.Add(d).Format(time.RFC3339Nano) }
	lines := []string{
		checkTurnLine(t, map[string]any{"type": "user", "timestamp": ts(-time.Hour), "message": map[string]any{"role": "user", "content": "An earlier fictional prompt."}}),
		checkTurnLine(t, map[string]any{"type": "assistant", "timestamp": ts(-59 * time.Minute), "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": "I'll always say this in the earlier turn."}}}}),
		checkTurnLine(t, map[string]any{"type": "user", "timestamp": ts(0), "message": map[string]any{"role": "user", "content": person}}),
		checkTurnLine(t, map[string]any{"type": "user", "isMeta": true, "timestamp": ts(time.Second), "message": map[string]any{"content": "a fictional meta entry"}}),
		checkTurnLine(t, map[string]any{"type": "assistant", "timestamp": ts(2 * time.Second), "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "name": "Bash", "input": map[string]any{"command": "true"}}}}}),
		checkTurnLine(t, map[string]any{"type": "user", "timestamp": ts(3 * time.Second), "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "content": "ok"}}}}),
	}
	lines = append(lines, extra...)
	lines = append(lines, checkTurnLine(t, map[string]any{"type": "assistant", "timestamp": ts(4 * time.Second), "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": reply}}}}))
	p := filepath.Join(t.TempDir(), "example-session.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func runCheckTurnWithStdin(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	old := checkTurnStdin
	checkTurnStdin = strings.NewReader(stdin)
	defer func() { checkTurnStdin = old }()
	return runCLIForCortexInitTest(append([]string{"cortex", "check-turn"}, args...)...)
}

func TestCortexCheckTurnClaudeStopHook(t *testing.T) {
	f := newCheckTurnFixture(t)
	cases := []struct {
		name      string
		reply     string
		active    bool
		missing   bool
		malformed bool
		touchAt   time.Time
		wantBlock bool
	}{
		{name: "commitment without a memory change blocks", reply: checkTurnCommitted, wantBlock: true},
		{name: "no commitment passes", reply: checkTurnPlain},
		{name: "memory changed after the turn began passes", reply: checkTurnCommitted, touchAt: checkTurnStart.Add(3 * time.Second)},
		{name: "memory changed before the turn began still blocks", reply: checkTurnCommitted, touchAt: checkTurnStart.Add(-time.Minute), wantBlock: true},
		{name: "stop hook already active passes", reply: checkTurnCommitted, active: true},
		{name: "missing transcript passes", reply: checkTurnCommitted, missing: true},
		{name: "malformed lines are skipped and still block", reply: checkTurnCommitted, malformed: true, wantBlock: true},
		{name: "malformed lines with no commitment pass", reply: checkTurnPlain, malformed: true},
		{name: "commitment inside a code block passes", reply: "Example:\n```\nFrom now on I'll test first.\n```"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f.touch(t, checkTurnStart.Add(-24*time.Hour))
			if !tc.touchAt.IsZero() {
				f.touch(t, tc.touchAt)
			}
			var extra []string
			if tc.malformed {
				extra = []string{`{"type":"assistant","message":`, `not json at all`, `{"type":"user","timestamp":"not a time","message":{"content":"broken"}}`}
			}
			transcript := writeCheckTurnTranscript(t, tc.reply, extra...)
			if tc.missing {
				transcript = filepath.Join(t.TempDir(), "absent.jsonl")
			}
			payload := checkTurnLine(t, map[string]any{"transcript_path": transcript, "stop_hook_active": tc.active, "cwd": f.repo, "hook_event_name": "Stop"})
			code, out, errOut := runCheckTurnWithStdin(t, payload, "--hook", "claude-code-stop")
			if code != exitOK || errOut != "" {
				t.Fatalf("hook exit %d stderr %q", code, errOut)
			}
			if !tc.wantBlock {
				if out != "" {
					t.Fatalf("want no output, got %q", out)
				}
				return
			}
			var got struct{ Decision, Reason string }
			if err := json.Unmarshal([]byte(out), &got); err != nil || got.Decision != "block" {
				t.Fatalf("want block, got %q", out)
			}
			for _, want := range []string{`"from now on"`, f.memoryDir, "If it is not"} {
				if !strings.Contains(got.Reason, want) {
					t.Fatalf("reason %q lacks %q", got.Reason, want)
				}
			}
		})
	}
}

func TestCortexCheckTurnHookLastMessageAndUnregistered(t *testing.T) {
	f := newCheckTurnFixture(t)
	f.touch(t, checkTurnStart.Add(-24*time.Hour))
	transcript := writeCheckTurnTranscript(t, checkTurnPlain)
	payload := checkTurnLine(t, map[string]any{"transcript_path": transcript, "last_assistant_message": "Going forward, I will link the example run.", "cwd": f.repo})
	if _, out, _ := runCheckTurnWithStdin(t, payload, "--hook", "claude-code-stop"); !strings.Contains(out, `"block"`) || !strings.Contains(out, "going forward") {
		t.Fatalf("last_assistant_message not checked: %q", out)
	}
	elsewhere := filepath.Join(t.TempDir(), "unregistered")
	if err := os.MkdirAll(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}
	payload = checkTurnLine(t, map[string]any{"transcript_path": writeCheckTurnTranscript(t, checkTurnCommitted), "cwd": elsewhere})
	if code, out, errOut := runCheckTurnWithStdin(t, payload, "--hook", "claude-code-stop"); code != exitOK || out != "" || errOut != "" {
		t.Fatalf("unregistered project must let the stop through: %d %q %q", code, out, errOut)
	}
	if code, out, _ := runCheckTurnWithStdin(t, "{not json", "--hook", "claude-code-stop"); code != exitOK || out != "" {
		t.Fatalf("bad payload must let the stop through: %d %q", code, out)
	}
}

func TestCortexCheckTurnCore(t *testing.T) {
	f := newCheckTurnFixture(t)
	f.touch(t, checkTurnStart.Add(-24*time.Hour))
	since := checkTurnStart.Format(time.RFC3339)

	code, out, _ := runCheckTurnWithStdin(t, checkTurnCommitted, "--text-file", "-", "--since", since, "--project", f.repo, "--json")
	var r struct {
		Status       string   `json:"status"`
		Phrases      []string `json:"phrases"`
		CheckedPaths []string `json:"checkedPaths"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("json: %v %q", err, out)
	}
	if code != exitUnrecordedTurn || r.Status != "unrecorded_commitment" || len(r.Phrases) != 1 || r.Phrases[0] != "from now on" || len(r.CheckedPaths) != 1 || r.CheckedPaths[0] != f.memoryDir {
		t.Fatalf("unrecorded: code %d %+v", code, r)
	}

	code, out, _ = runCheckTurnWithStdin(t, "", "--text", checkTurnPlain, "--since", since, "--project", f.repo)
	if code != exitOK || !strings.HasPrefix(out, "ok:") {
		t.Fatalf("plain: %d %q", code, out)
	}

	f.touch(t, checkTurnStart.Add(time.Minute))
	code, out, _ = runCheckTurnWithStdin(t, "", "--text", checkTurnCommitted, "--since", since, "--project", f.repo, "--json")
	if code != exitOK || !strings.Contains(out, `"status":"ok"`) || !strings.Contains(out, "example-note.md") {
		t.Fatalf("recorded: %d %q", code, out)
	}

	for _, args := range [][]string{
		{"--text", "x"},
		{"--text", "x", "--since", "yesterday"},
		{"--text", "x", "--text-file", "-", "--since", since},
	} {
		if code, _, _ := runCheckTurnWithStdin(t, "", args...); code != exitUsage {
			t.Fatalf("%v: want usage exit, got %d", args, code)
		}
	}
	for _, args := range [][]string{
		{"--hook", "other-harness"},
		{"--hook", "claude-code-stop", "--json"},
		{"--hook=claude-code-stop", "--unknown-flag"},
		{"--hook", "claude-code-stop", "-c", "a.yaml", "--project", "b"},
		{"-hook", "claude-code-stop", "extra"},
	} {
		if code, out, _ := runCheckTurnWithStdin(t, "{}", args...); code != exitOK || out != "" {
			t.Fatalf("%v: hook mode must let the stop through, got %d %q", args, code, out)
		}
	}
	code, out, _ = runCheckTurnWithStdin(t, "", "--text", checkTurnCommitted, "--since", since, "--slug", "example-svc", "--json")
	if code != exitOK || !strings.Contains(out, `"checkedPaths":["`+testpath.InJSON(f.memoryDir)+`"]`) {
		t.Fatalf("slug: %d %q", code, out)
	}
	if code, _, _ := runCheckTurnWithStdin(t, "", "--text", "x", "--since", since, "-c", "a.yaml", "--slug", "example-svc"); code != exitUsage {
		t.Fatalf("-c with --slug: want usage exit, got %d", code)
	}
	elsewhere := t.TempDir()
	if code, _, errOut := runCheckTurnWithStdin(t, "", "--text", checkTurnCommitted, "--since", since, "--project", elsewhere); code != exitFailed || !strings.Contains(errOut, "not registered") {
		t.Fatalf("unregistered core: %d %q", code, errOut)
	}
}

func TestCortexCheckTurnWorktreeFindsMainCheckout(t *testing.T) {
	f := newCheckTurnFixture(t)
	worktree := filepath.Join(t.TempDir(), "example-worktree")
	if err := os.MkdirAll(filepath.Join(worktree, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	gitdir := filepath.Join(f.repo, ".git", "worktrees", "example-worktree")
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: "+gitdir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	target, err := resolveCheckTurnTarget(checkTurnWhere{}, filepath.Join(worktree, "src"))
	if err != nil || target.memoryDir != f.memoryDir {
		t.Fatalf("worktree target: %+v %v", target, err)
	}
}

func TestCortexHookPrintClaudeCode(t *testing.T) {
	root := t.TempDir()
	isolateTestUserDir(t, root)
	t.Chdir(root)
	code, out, _ := runCLIForCortexInitTest("cortex", "hook", "print", "claude-code")
	var snippet struct {
		Hooks struct {
			Stop []struct {
				Hooks []struct {
					Type    string `json:"type"`
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"Stop"`
		} `json:"hooks"`
	}
	if code != exitOK || json.Unmarshal([]byte(out), &snippet) != nil || len(snippet.Hooks.Stop) != 1 || snippet.Hooks.Stop[0].Hooks[0].Command != "looptender cortex check-turn --hook claude-code-stop 2>/dev/null || true" {
		t.Fatalf("snippet: %d %q", code, out)
	}
	code, out, _ = runCLIForCortexInitTest("cortex", "hook", "print", "claude-code", "--slug", "example-svc")
	if code != exitOK || !strings.Contains(out, `"looptender cortex check-turn --hook claude-code-stop --slug example-svc 2>/dev/null || true"`) {
		t.Fatalf("slug snippet: %d %q", code, out)
	}
	if code, _, _ := runCLIForCortexInitTest("cortex", "hook", "print", "claude-code", "--slug", "Bad Slug"); code != exitUsage {
		t.Fatalf("bad slug: %d", code)
	}
	if code, _, _ := runCLIForCortexInitTest("cortex", "hook", "print", "other-harness"); code != exitUsage {
		t.Fatalf("unknown harness: %d", code)
	}
}

func TestCortexHookPrintClaudeCodeCombined(t *testing.T) {
	f := newCheckTurnFixture(t)
	type hookEntry struct {
		Matcher string `json:"matcher"`
		Hooks   []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	}
	parse := func(out string) map[string][]hookEntry {
		var snippet struct {
			Hooks map[string][]hookEntry `json:"hooks"`
		}
		if err := json.Unmarshal([]byte(out), &snippet); err != nil {
			t.Fatalf("snippet %q: %v", out, err)
		}
		return snippet.Hooks
	}
	code, out, errOut := runCLIForCortexInitTest("cortex", "hook", "print", "claude-code", "--slug", "example-svc")
	hooks := parse(out)
	if code != exitOK || errOut != "" || len(hooks) != 2 || len(hooks["Stop"]) != 1 || len(hooks["PostToolUse"]) != 1 {
		t.Fatalf("combined: %d %q %q", code, out, errOut)
	}
	if got := hooks["PostToolUse"][0]; got.Matcher != cortexUsageHookSettings("example-svc")["hooks"].(map[string]any)["PostToolUse"].([]any)[0].(map[string]any)["matcher"] || got.Hooks[0].Command != "looptender cortex usage hook --slug example-svc 2>/dev/null || true" {
		t.Fatalf("usage hook %+v", got)
	}

	t.Chdir(f.repo)
	code, out, errOut = runCLIForCortexInitTest("cortex", "hook", "print", "claude-code")
	hooks = parse(out)
	if code != exitOK || errOut != "" || hooks["Stop"][0].Hooks[0].Command != "looptender cortex check-turn --hook claude-code-stop 2>/dev/null || true" || len(hooks["PostToolUse"]) != 1 || hooks["PostToolUse"][0].Hooks[0].Command != "looptender cortex usage hook --slug example-svc 2>/dev/null || true" {
		t.Fatalf("registered working directory: %d %q %q", code, out, errOut)
	}

	cfg := filepath.Join(t.TempDir(), "looptender.yaml")
	code, out, _ = runCLIForCortexInitTest("cortex", "hook", "print", "claude-code", "-c", cfg, "--slug", "example-svc")
	hooks = parse(out)
	if code != exitOK || !strings.Contains(hooks["Stop"][0].Hooks[0].Command, " -c ") || strings.Contains(hooks["Stop"][0].Hooks[0].Command, "--slug") || len(hooks["PostToolUse"]) != 1 {
		t.Fatalf("config with slug: %d %q", code, out)
	}
	code, out, errOut = runCLIForCortexInitTest("cortex", "hook", "print", "claude-code", "-c", cfg)
	hooks = parse(out)
	if code != exitOK || len(hooks) != 1 || len(hooks["Stop"]) != 1 || !strings.Contains(errOut, "usage hook is left out") {
		t.Fatalf("config without slug, in a registered checkout: %d %q %q", code, out, errOut)
	}

	t.Chdir(t.TempDir())
	code, out, errOut = runCLIForCortexInitTest("cortex", "hook", "print", "claude-code")
	hooks = parse(out)
	if code != exitOK || len(hooks) != 1 || len(hooks["Stop"]) != 1 || !strings.Contains(errOut, "usage hook is left out") {
		t.Fatalf("unregistered working directory: %d %q %q", code, out, errOut)
	}
}

type panickingReader struct{}

func (panickingReader) Read([]byte) (int, error) { panic("fictional failure") }

func TestCortexCheckTurnHookRecoversFromAPanic(t *testing.T) {
	old := checkTurnStdin
	checkTurnStdin = panickingReader{}
	defer func() { checkTurnStdin = old }()
	if code, out, _ := runCLIForCortexInitTest("cortex", "check-turn", "--hook", "claude-code-stop"); code != exitOK || out != "" {
		t.Fatalf("panic in hook mode must let the stop through: %d %q", code, out)
	}
}

func TestCortexCheckTurnCorrections(t *testing.T) {
	f := newCheckTurnFixture(t)
	cases := []struct {
		name      string
		person    string
		touchAt   time.Time
		active    bool
		wantBlock bool
	}{
		{name: "correction without a memory change blocks", person: "why did you open the example PR without running the linter", wantBlock: true},
		{name: "standing don't blocks", person: "please don't squash the example branch again", wantBlock: true},
		{name: "correction with a memory change passes", person: "I told you to keep the example notes short", touchAt: checkTurnStart.Add(3 * time.Second)},
		{name: "plain question passes", person: "why does the example cache miss on Mondays?"},
		{name: "don't worry passes", person: "don't worry about the example flake"},
		{name: "quoted correction passes", person: "the example docs quote \"why did you do that\" as a sample"},
		{name: "agent message passes", person: "[bb message from thread:thr_example] why did you skip the example step again"},
		{name: "stop hook already active passes", person: "why did you open the example PR without running the linter", active: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f.touch(t, checkTurnStart.Add(-24*time.Hour))
			if !tc.touchAt.IsZero() {
				f.touch(t, tc.touchAt)
			}
			transcript := writeCheckTurnTranscriptFrom(t, tc.person, checkTurnPlain)
			payload := checkTurnLine(t, map[string]any{"transcript_path": transcript, "stop_hook_active": tc.active, "cwd": f.repo})
			code, out, errOut := runCheckTurnWithStdin(t, payload, "--hook", "claude-code-stop")
			if code != exitOK || errOut != "" {
				t.Fatalf("hook exit %d stderr %q", code, errOut)
			}
			if !tc.wantBlock {
				if out != "" {
					t.Fatalf("want no output, got %q", out)
				}
				return
			}
			var got struct{ Decision, Reason string }
			if err := json.Unmarshal([]byte(out), &got); err != nil || got.Decision != "block" {
				t.Fatalf("want block, got %q", out)
			}
			for _, want := range []string{"reads as a correction", f.memoryDir, ".proposals/", "If it is not a correction"} {
				if !strings.Contains(got.Reason, want) {
					t.Fatalf("reason %q lacks %q", got.Reason, want)
				}
			}
		})
	}

	since := checkTurnStart.Format(time.RFC3339)
	f.touch(t, checkTurnStart.Add(-24*time.Hour))
	code, out, _ := runCheckTurnWithStdin(t, "you forgot the example changelog entry", "--message-file", "-", "--since", since, "--project", f.repo, "--json")
	var r struct {
		Status      string   `json:"status"`
		Phrases     []string `json:"phrases"`
		Corrections []string `json:"corrections"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("json: %v %q", err, out)
	}
	if code != exitUnrecordedTurn || r.Status != "unrecorded_correction" || len(r.Phrases) != 0 || len(r.Corrections) != 1 || r.Corrections[0] != "you forgot" {
		t.Fatalf("unrecorded correction: code %d %+v", code, r)
	}
	code, out, _ = runCheckTurnWithStdin(t, "", "--message", "you forgot the example changelog entry", "--since", since, "--project", f.repo)
	if code != exitUnrecordedTurn || !strings.HasPrefix(out, "unrecorded correction (\"you forgot\")") {
		t.Fatalf("text output: %d %q", code, out)
	}
	if code, _, _ := runCheckTurnWithStdin(t, "", "--text-file", "-", "--message-file", "-", "--since", since); code != exitUsage {
		t.Fatalf("two standard inputs: want usage exit, got %d", code)
	}
}
