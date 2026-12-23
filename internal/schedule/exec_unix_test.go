//go:build unix

package schedule

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/testexec"
)

func fakeCLI(t *testing.T, body string) (cli, record string) {
	t.Helper()
	dir := t.TempDir()
	record = filepath.Join(dir, "record")
	cli = filepath.Join(dir, "fake-agent")
	script := "#!/bin/sh\n" +
		"{ echo \"argv=$*\"; echo \"pwd=$(pwd -P)\"; echo \"account=$CLAUDE_CONFIG_DIR\"; echo \"stdin=$(cat)\"; } > '" + record + "'\n" + body + "\n"
	if err := os.WriteFile(cli, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return cli, record
}

func claudeJob(t *testing.T) Job {
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return Job{Occurrence: "sch_00000000000a@20261207T1000Z",
		Route:   Route{ID: "example-large", Provider: "claude-code", Model: "example-large", Effort: "high", AccountDir: "/private/example/account"},
		Workdir: work, Prompt: []byte("Summarise the fictional example backlog."), Timeout: time.Minute}
}

func TestProcessExecutorRunsTheRouteHeadless(t *testing.T) {
	cli, record := fakeCLI(t, `echo '{"type":"result","subtype":"success","is_error":false,"session_id":"example-session"}'`)
	p := ProcessExecutor{Dir: t.TempDir(), cli: map[string]string{"claude-code": cli}}
	job := claudeJob(t)
	pid := 0
	res := p.Run(context.Background(), job, func(n int) error { pid = n; return nil })
	if !res.Started || !res.Completed || res.ExitCode == nil || *res.ExitCode != 0 || pid == 0 {
		t.Fatalf("result %+v pid %d", res, pid)
	}
	raw, _ := os.ReadFile(record)
	got := string(raw)
	for _, want := range []string{"-p --output-format json --model example-large --effort high", "pwd=" + job.Workdir, "account=/private/example/account", "stdin=Summarise the fictional example backlog."} {
		if !strings.Contains(got, want) {
			t.Errorf("record lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "--resume") {
		t.Error("a scheduled run resumed a session")
	}
}

func TestARouteWithNoAccountFolderRunsInTheDefaultClaudeFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := os.Unsetenv("CLAUDE_CONFIG_DIR"); err != nil {
		t.Fatal(err)
	}
	folderOfSession := func() string {
		cli, record := fakeCLI(t, `echo "${CLAUDE_CONFIG_DIR-$HOME/.claude}" > "$(dirname "$0")/folder"; echo '{"type":"result","subtype":"success","is_error":false}'`)
		job := claudeJob(t)
		job.Route.AccountDir = ""
		p := ProcessExecutor{Dir: t.TempDir(), cli: map[string]string{"claude-code": cli}}
		if res := p.Run(context.Background(), job, func(int) error { return nil }); !res.Completed {
			t.Fatalf("result %+v", res)
		}
		raw, err := os.ReadFile(filepath.Join(filepath.Dir(record), "folder"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(raw))
	}
	check := func(want string, fromVariable bool) {
		t.Helper()
		dir, variable, err := DefaultClaudeFolder()
		session := folderOfSession()
		if err != nil || dir != want || variable != fromVariable || session != want {
			t.Fatalf("checked %q (%v, %v), the session used %q, want %q", dir, variable, err, session, want)
		}
	}
	check(filepath.Join(home, ".claude"), false)
	t.Setenv("CLAUDE_CONFIG_DIR", "/private/example/inherited")
	check("/private/example/inherited", true)
}

func TestProcessExecutorReadsOnlyStructuredResults(t *testing.T) {
	cases := []struct {
		name, body string
		check      func(Result) bool
	}{
		{"refusal holds", `echo '{"type":"result","subtype":"success","is_error":false,"stop_reason":"refusal"}'`, func(r Result) bool { return r.Declined && !r.Completed && r.Class == "refused" }},
		{"prose success is not completion", `echo 'All done, everything succeeded.'`, func(r Result) bool { return !r.Completed && r.ExitCode != nil && *r.ExitCode == 0 }},
		{"exit code wins", `echo '{"type":"result","subtype":"success","is_error":false}'; exit 3`, func(r Result) bool { return !r.Completed && *r.ExitCode == 3 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cli, _ := fakeCLI(t, tc.body)
			p := ProcessExecutor{Dir: t.TempDir(), cli: map[string]string{"claude-code": cli}}
			if res := p.Run(context.Background(), claudeJob(t), func(int) error { return nil }); !tc.check(res) {
				t.Fatalf("result %+v", res)
			}
		})
	}
}

func TestProcessExecutorTimeoutEndsTheProcessGroup(t *testing.T) {
	cli, _ := fakeCLI(t, `sleep 30 & wait`)
	p := ProcessExecutor{Dir: t.TempDir(), cli: map[string]string{"claude-code": cli}}
	job := claudeJob(t)
	job.Timeout = 300 * time.Millisecond
	start := time.Now()
	res := p.Run(context.Background(), job, func(int) error { return nil })
	if !res.TimedOut || time.Since(start) > 8*time.Second {
		t.Fatalf("result %+v after %s", res, time.Since(start))
	}
}

func TestProcessExecutorEndsTheRunWhenItCannotRecordIt(t *testing.T) {
	cli, _ := fakeCLI(t, `sleep 30`)
	p := ProcessExecutor{Dir: t.TempDir(), cli: map[string]string{"claude-code": cli}}
	start := time.Now()
	res := p.Run(context.Background(), claudeJob(t), func(int) error { return os.ErrPermission })
	if !res.Stopped || time.Since(start) > 8*time.Second {
		t.Fatalf("result %+v after %s", res, time.Since(start))
	}
}

func commandStandIn(t *testing.T, body string) (self, record string) {
	t.Helper()
	dir := t.TempDir()
	record = filepath.Join(dir, "record")
	self = filepath.Join(dir, "example-looptender")
	testexec.Script(t, self, "#!/bin/sh\n"+
		"{ echo \"argv=$*\"; echo \"pwd=$(pwd -P)\"; echo \"account=$CLAUDE_CONFIG_DIR\"; echo \"thread=$BB_THREAD_ID\"; echo \"loop=$LOOPTENDER_SUPERVISED_LOOP$KEEPGOING_SUPERVISED_LOOP\"; echo \"stdin=$(cat)\"; } > '"+record+"'\n"+body+"\n")
	return self, record
}

func commandJob() Job {
	return Job{Occurrence: "sch_00000000000b@20261208T0630Z", Timeout: time.Minute,
		Command: []string{"cortex", "audit", "turns", "--since", "24h", "--slug", "example-project", "--max-cost-usd", "0.5", "--json"}}
}

func TestProcessExecutorRunsTheCommandDirectly(t *testing.T) {
	self, record := commandStandIn(t, `echo '{"summary":{"stoppedAtCap":true},"findings":[]}'`)
	t.Setenv("BB_THREAD_ID", "thr_example")
	t.Setenv("LOOPTENDER_SUPERVISED_LOOP", "example-loop")
	t.Setenv("KEEPGOING_SUPERVISED_LOOP", "example-loop")
	t.Setenv("CLAUDE_CONFIG_DIR", "/private/example/login")
	dir := t.TempDir()
	p := ProcessExecutor{Dir: dir, self: self, cli: map[string]string{"claude-code": "/nonexistent/example-agent"}}
	res := p.Run(context.Background(), commandJob(), func(int) error { return nil })
	if !res.Started || !res.Completed || !res.Partial {
		t.Fatalf("result %+v", res)
	}
	raw, _ := os.ReadFile(record)
	got := string(raw)
	real, _ := filepath.EvalSymlinks(dir)
	for _, want := range []string{"argv=cortex audit turns --since 24h --slug example-project --max-cost-usd 0.5 --json\n", "pwd=" + real + "\n", "account=/private/example/login\n", "stdin=\n", "thread=\n", "loop=\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("record lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "thr_example") {
		t.Error("the command inherited the BB thread marker")
	}
}

func TestProcessExecutorReadsTheCommandResultOnly(t *testing.T) {
	cases := []struct {
		name, body string
		timeout    time.Duration
		check      func(Result) bool
	}{
		{"complete", `echo '{"summary":{"stoppedAtCap":false}}'`, time.Minute, func(r Result) bool { return r.Completed && !r.Partial }},
		{"prose is not completion", `echo 'turn audit: all good'`, time.Minute, func(r Result) bool { return !r.Completed && r.ExitCode != nil && *r.ExitCode == 0 }},
		{"exit code wins", `echo '{"summary":{"stoppedAtCap":false}}'; exit 1`, time.Minute, func(r Result) bool { return !r.Completed && *r.ExitCode == 1 }},
		{"timeout", `sleep 30 & wait`, 2 * time.Second, func(r Result) bool { return r.TimedOut && !r.Completed }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			self, _ := commandStandIn(t, tc.body)
			job := commandJob()
			job.Timeout = tc.timeout
			p := ProcessExecutor{Dir: t.TempDir(), self: self}
			if res := p.Run(context.Background(), job, func(int) error { return nil }); !tc.check(res) {
				t.Fatalf("result %+v", res)
			}
		})
	}
}

func TestProcessExecutorDropsInheritedBillingForClaudeCode(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "example-anthropic-key-value-0000")
	t.Setenv("CLAUDE_CODE_USE_BEDROCK", "1")
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:47100")
	cli, record := fakeCLI(t, `env > "$(dirname "$0")/env"; echo '{"type":"result","subtype":"success","is_error":false,"session_id":"example-session"}'`)
	p := ProcessExecutor{Dir: t.TempDir(), cli: map[string]string{"claude-code": cli}}
	if res := p.Run(context.Background(), claudeJob(t), func(int) error { return nil }); !res.Completed {
		t.Fatalf("result %+v", res)
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(record), "env"))
	if err != nil {
		t.Fatal(err)
	}
	env := string(raw)
	if strings.Contains(env, "ANTHROPIC_API_KEY=") || strings.Contains(env, "CLAUDE_CODE_USE_BEDROCK=") {
		t.Fatalf("a scheduled Claude Code session inherited a billing variable")
	}
	if !strings.Contains(env, "ANTHROPIC_BASE_URL=http://127.0.0.1:47100") {
		t.Fatal("the routing variable was dropped")
	}
}

func TestScheduledSessionsInheritCodexVariablesOnlyWhereTheyDoNotBill(t *testing.T) {
	const planted = "example-codex-key-value-0000"
	inherited := map[string]string{"CODEX_API_KEY": planted, "OPENAI_API_KEY": "example-openai-key-value-0000", "ANTHROPIC_BASE_URL": "http://127.0.0.1:47100", "EXAMPLE_UNRELATED": "kept"}
	for name, value := range inherited {
		t.Setenv(name, value)
	}
	dump := `env > "$(dirname "$0")/env"; `
	codex := claudeJob(t)
	codex.Route.Provider = "codex"
	for name, tc := range map[string]struct {
		job     Job
		output  string
		removed string
	}{
		"codex":       {codex, `printf '%s\n' '{"type":"thread.started","thread_id":"example-thread"}' '{"type":"turn.completed","usage":{}}'`, "CODEX_API_KEY"},
		"claude code": {claudeJob(t), `echo '{"type":"result","subtype":"success","is_error":false}'`, ""},
		"command":     {commandJob(), `echo '{"summary":{"stoppedAtCap":false}}'`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			var cli, record string
			p := ProcessExecutor{Dir: t.TempDir()}
			if tc.job.Command != nil {
				cli, record = commandStandIn(t, dump+tc.output)
				p.self = cli
			} else {
				cli, record = fakeCLI(t, dump+tc.output)
				p.cli = map[string]string{tc.job.Route.Provider: cli}
			}
			res := p.Run(context.Background(), tc.job, func(int) error { return nil })
			if !res.Completed || strings.Contains(fmt.Sprintf("%+v", res), planted) {
				t.Fatalf("result %+v", res)
			}
			raw, err := os.ReadFile(filepath.Join(filepath.Dir(record), "env"))
			if err != nil {
				t.Fatal(err)
			}
			env := "\n" + string(raw)
			for name, value := range inherited {
				if got := strings.Contains(env, "\n"+name+"="+value+"\n"); got != (name != tc.removed) {
					t.Errorf("%s inherited: %v", name, got)
				}
			}
			argv, err := os.ReadFile(record)
			if err != nil || strings.Contains(string(argv), planted) || tc.removed != "" && strings.Contains(env, planted) {
				t.Errorf("the key reached the session: %v", err)
			}
		})
	}
}
