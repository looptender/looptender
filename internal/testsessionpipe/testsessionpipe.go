package testsessionpipe

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/winbatch"
)

const (
	ProgramEnv    = "LOOPTENDER_SESSIONPIPE_PROGRAM"
	RequiredEnv   = "LOOPTENDER_SESSIONPIPE_PROGRAM_REQUIRED"
	SinkTierEnv   = "LOOPTENDER_SESSIONPIPE_PROGRAM_SINK_TIER"
	LimitsTierEnv = "LOOPTENDER_SESSIONPIPE_PROGRAM_LIMITS_TIER"
	Harness       = "claude-code"
	AskedByEnv    = "SESSIONPIPE_ASKED_BY"
	SessionID     = "12345678-1234-4123-8123-123456789abc"
	AskedID       = "87654321-4321-4123-8123-cba987654321"
	Prompt        = "Fictional prompt: list the example files"
	Folder        = "example-project"
)

var passed = []string{"PATHEXT", "SYSTEMROOT", "SystemRoot", "WINDIR", "COMSPEC", "ComSpec", "LANG", "LC_ALL", "TZ",
	"NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE", "SYSTEMDRIVE", "SystemDrive"}

var cleared = []string{"CLAUDE_CONFIG_DIR", "CLAUDE_CODE_SESSION_ID", "CODEX_HOME", "CODEX_SESSION_ID",
	"SESSIONPIPE_ASK_CHAIN", "SESSIONPIPE_ASKED_BY", "SESSIONPIPE_LAUNCHED_BY", "SESSIONPIPE_TRIGGERED_BY",
	"SESSIONPIPE_SERVICE", "SESSIONPIPE_SERVICE_LABEL", "SESSIONPIPE_CLAUDE", "SESSIONPIPE_CODEX", "SESSIONPIPE_NO_WORKER",
	"XDG_RUNTIME_DIR"}

type Lab struct {
	t          testing.TB
	Program    string
	EventsFile string
	LimitsFile string
	Harness    string
	ID         string
	Session    string
	Version    string
	Work       string
	Home       string
	node       string
	hook       string
	work       string
	env        []string
}

func Start(t testing.TB) *Lab {
	t.Helper()
	return StartFor(t, Harness, SessionID)
}

func StartFor(t testing.TB, harness, id string) *Lab {
	t.Helper()
	program := os.Getenv(ProgramEnv)
	if program == "" {
		if os.Getenv(RequiredEnv) != "" {
			t.Fatalf("%s is set but %s names no sessionpipe program", RequiredEnv, ProgramEnv)
		}
		t.Skipf("set %s to a sessionpipe program to run this against it in a scratch home", ProgramEnv)
	}
	program, err := filepath.Abs(program)
	if err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("node is needed to run sessionpipe's hook program: %v", err)
	}
	root, err := os.MkdirTemp("", "splab")
	if err != nil {
		t.Fatal(err)
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	t.Cleanup(func() {
		for range 20 {
			if os.RemoveAll(root) == nil {
				return
			}
			time.Sleep(250 * time.Millisecond)
		}
	})
	home := filepath.Join(root, "home")
	l := &Lab{t: t, Program: program, node: node, hook: hookProgram(t, program), Harness: harness, ID: id, Session: harness + ":" + id,
		EventsFile: filepath.Join(root, "out", "events.jsonl"), Work: filepath.Join(root, "work", Folder), Home: home}
	l.work = l.Work
	for _, dir := range []string{home, filepath.Dir(l.EventsFile), l.work, filepath.Join(root, "tmp")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	socket := filepath.Join(root, "s")
	if runtime.GOOS == "windows" {
		name := make([]byte, 8)
		if _, err := rand.Read(name); err != nil {
			t.Fatal(err)
		}
		socket = `\\.\pipe\looptender-test-` + hex.EncodeToString(name)
	}
	scratch := map[string]string{
		"HOME": home, "USERPROFILE": home,
		"APPDATA": filepath.Join(home, "AppData", "Roaming"), "LOCALAPPDATA": filepath.Join(home, "AppData", "Local"),
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"), "XDG_STATE_HOME": filepath.Join(home, ".local", "state"),
		"XDG_DATA_HOME": filepath.Join(home, ".local", "share"), "XDG_CACHE_HOME": filepath.Join(home, ".cache"),
		"SESSIONPIPE_CONFIG": filepath.Join(home, ".config", "sessionpipe"),
		"SESSIONPIPE_STATE":  filepath.Join(home, ".local", "state", "sessionpipe"),
		"SESSIONPIPE_DATA":   filepath.Join(home, ".local", "share", "sessionpipe"),
		"SESSIONPIPE_SOCKET": socket, "SESSIONPIPE_SECRETS": "file", "SESSIONPIPE_NO_UPDATE_CHECK": "1",
		"TMPDIR": filepath.Join(root, "tmp"), "TEMP": filepath.Join(root, "tmp"), "TMP": filepath.Join(root, "tmp"),
	}
	for _, name := range cleared {
		unset(t, name)
	}
	for name, value := range scratch {
		t.Setenv(name, value)
		l.env = append(l.env, name+"="+value)
	}
	l.env = append(l.env, "PATH="+programPath(t, root, node))
	for _, name := range passed {
		if value, ok := os.LookupEnv(name); ok {
			l.env = append(l.env, name+"="+value)
		}
	}
	version, err := l.Output(t.Context(), l.Program, []string{"--version"})
	if err != nil {
		t.Fatalf("sessionpipe --version: %v", err)
	}
	l.Version = strings.TrimSpace(string(version))
	l.must("install", "--"+harness, "--machine", "example-machine", "--no-status-line")
	tier := os.Getenv(SinkTierEnv)
	if tier == "" {
		tier = "0"
	}
	l.must("sink", "add", "file:"+l.EventsFile, "--tier", tier, "--name", "looptender")
	return l
}

func programPath(t testing.TB, root, node string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		system := os.Getenv("SystemRoot")
		if system == "" {
			system = os.Getenv("SYSTEMROOT")
		}
		return strings.Join([]string{filepath.Dir(node), filepath.Join(system, "System32"), system}, string(os.PathListSeparator))
	}
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(node, filepath.Join(bin, "node")); err != nil {
		t.Fatal(err)
	}
	return strings.Join([]string{bin, "/usr/bin", "/bin"}, string(os.PathListSeparator))
}

func unset(t testing.TB, name string) {
	old, ok := os.LookupEnv(name)
	if !ok {
		return
	}
	t.Setenv(name, old)
	if err := os.Unsetenv(name); err != nil {
		t.Fatal(err)
	}
}

func hookProgram(t testing.TB, program string) string {
	t.Helper()
	places := []string{
		filepath.Join(filepath.Dir(program), "..", "sessionpipe", "dist", "hook.js"),
		filepath.Join(filepath.Dir(program), "node_modules", "sessionpipe", "dist", "hook.js"),
		filepath.Join(filepath.Dir(program), "..", "lib", "node_modules", "sessionpipe", "dist", "hook.js"),
	}
	if resolved, err := filepath.EvalSymlinks(program); err == nil {
		places = append([]string{filepath.Join(filepath.Dir(resolved), "hook.js")}, places...)
	}
	for _, place := range places {
		if info, err := os.Stat(place); err == nil && info.Mode().IsRegular() {
			return place
		}
	}
	t.Fatalf("sessionpipe's hook program was not found beside %s", filepath.Base(program))
	return ""
}

func (l *Lab) command(ctx context.Context, program string, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = l.env
	cmd.Dir = l.work
	cmd.WaitDelay = 2 * time.Second
	winbatch.Quote(cmd)
	return cmd
}

func (l *Lab) Output(ctx context.Context, program string, args []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := l.command(ctx, program, args)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return out.Bytes(), err
}

func (l *Lab) must(args ...string) {
	l.t.Helper()
	ctx, cancel := context.WithTimeout(l.t.Context(), time.Minute)
	defer cancel()
	cmd := l.command(ctx, l.Program, args)
	if out, err := cmd.CombinedOutput(); err != nil {
		l.t.Fatalf("sessionpipe %s: %v\n%s", args[0], err, out)
	}
}

func (l *Lab) Hook(event string, extra map[string]any) {
	l.t.Helper()
	l.HookFor(SessionID, "", event, extra)
}

func (l *Lab) HookFor(session, askedBy, event string, extra map[string]any) {
	l.t.Helper()
	payload := map[string]any{
		"session_id":      session,
		"transcript_path": filepath.Join(filepath.Dir(l.work), "transcripts", session+".jsonl"),
		"cwd":             l.work,
		"hook_event_name": event,
	}
	for k, v := range extra {
		payload[k] = v
	}
	l.send(askedBy, event, payload)
}

func (l *Lab) Send(event string, payload map[string]any) {
	l.t.Helper()
	l.send("", event, payload)
}

func (l *Lab) send(askedBy, event string, payload map[string]any) {
	l.t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		l.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(l.t.Context(), time.Minute)
	defer cancel()
	cmd := l.command(ctx, l.node, []string{l.hook, l.Harness, event})
	if askedBy != "" {
		cmd.Env = append(append([]string(nil), l.env...), AskedByEnv+"="+askedBy)
	}
	cmd.Stdin = bytes.NewReader(body)
	if out, err := cmd.CombinedOutput(); err != nil {
		l.t.Fatalf("sessionpipe hook %s: %v\n%s", event, err, out)
	}
}

func (l *Lab) AddLimitsSink() string {
	l.t.Helper()
	l.LimitsFile = filepath.Join(filepath.Dir(filepath.Dir(l.EventsFile)), "limits", "limits.jsonl")
	if err := os.MkdirAll(filepath.Dir(l.LimitsFile), 0o700); err != nil {
		l.t.Fatal(err)
	}
	if err := os.WriteFile(l.LimitsFile, nil, 0o600); err != nil {
		l.t.Fatal(err)
	}
	tier := os.Getenv(LimitsTierEnv)
	if tier == "" {
		tier = "1"
	}
	l.must("sink", "add", "file:"+l.LimitsFile, "--tier", tier, "--name", "looptender-limits")
	return l.LimitsFile
}

func (l *Lab) types(file, session string) []string {
	f, err := os.Open(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		l.t.Fatal(err)
	}
	defer f.Close()
	var types []string
	lines := bufio.NewScanner(f)
	lines.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for lines.Scan() {
		var e struct {
			Type    string `json:"type"`
			Harness struct {
				Name string `json:"name"`
			} `json:"harness"`
			Session struct {
				ID string `json:"id"`
			} `json:"session"`
		}
		if json.Unmarshal(lines.Bytes(), &e) == nil && e.Session.ID == session && e.Harness.Name == l.Harness {
			types = append(types, e.Type)
		}
	}
	return types
}

func (l *Lab) WaitFor(eventType string, count int) {
	l.t.Helper()
	l.WaitForSession(l.ID, eventType, count)
}

func (l *Lab) WaitForSession(session, eventType string, count int) {
	l.t.Helper()
	l.waitIn(l.EventsFile, "tier-0", session, eventType, count)
	if l.LimitsFile != "" {
		l.waitIn(l.LimitsFile, "limits", session, eventType, count)
	}
}

func (l *Lab) WaitForLimits(eventType string, count int) {
	l.t.Helper()
	l.waitIn(l.LimitsFile, "limits", l.ID, eventType, count)
}

func (l *Lab) waitIn(file, name, session, eventType string, count int) {
	l.t.Helper()
	var seen []string
	for until := time.Now().Add(time.Minute); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
		seen = l.types(file, session)
		n := 0
		for _, typ := range seen {
			if typ == eventType {
				n++
			}
		}
		if n >= count {
			return
		}
	}
	l.t.Fatalf("sessionpipe %s wrote no %s number %d to the %s file within a minute; it wrote %q", l.Version, eventType, count, name, seen)
}

func (l *Lab) Step(event string, extra map[string]any, eventType string, count int) {
	l.t.Helper()
	l.Hook(event, extra)
	l.WaitFor(eventType, count)
}

func (l *Lab) Types() []string { return l.types(l.EventsFile, l.ID) }

func (l *Lab) HookEnv(name, value string) { l.env = append(l.env, name+"="+value) }
