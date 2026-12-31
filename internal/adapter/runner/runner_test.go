//go:build unix

package runner

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/testexec"
)

func fakeCLI(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fake-cli")
	testexec.Script(t, p, "#!/bin/sh\n"+body+"\n")
	return p
}

func waitPhase(t *testing.T, d Dir, want Phase) Status {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		st, err := d.Status()
		if err != nil {
			t.Fatal(err)
		}
		if st.Phase == want {
			return st
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("phase never reached %s", want)
	return Status{}
}

const claudeOK = `{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-000000000001","api_error_status":null,"stop_reason":"end_turn","terminal_reason":"completed","result":"done"}`
const claudeLimited = `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001","api_error_status":429,"result":"You have hit your usage limit"}`
const claudeForbidden = `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001","api_error_status":403,"result":"example"}`
const claudeRefused = `{"type":"result","subtype":"success","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001","api_error_status":null,"stop_reason":"refusal","result":"example"}`
const claudeRefusedQuietly = `{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-000000000001","api_error_status":null,"stop_reason":"refusal","result":"example"}`
const claudeForbiddenAfterAuthSubtype = `{"type":"result","subtype":"authentication_failed","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001","api_error_status":null,"terminal_reason":"forbidden","result":"example"}`
const claudeProseOnly = `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"s","api_error_status":null,"result":"usage limit reached 429"}`

func TestClaudeTurnLifecycle(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	cli := fakeCLI(t, `echo "$@" > `+argsFile+`; cat > `+filepath.Join(dir, "got-prompt")+`; sleep 0.3; echo '`+claudeOK+`'`)
	c := NewClaude(config.Claude{CLI: cli, Workdir: dir, Model: "sonnet"}, filepath.Join(dir, "target"))
	ctx := context.Background()

	if obs, _ := c.Observe(ctx); obs.State != decide.Idle || !obs.TurnCompletedAt.IsZero() {
		t.Fatalf("never run should be idle: %+v", obs)
	}
	if err := c.Send(ctx, "first turn", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	if obs, _ := c.Observe(ctx); obs.State != decide.Active {
		t.Fatalf("expected active: %+v", obs)
	}
	if _, ok := c.Send(ctx, "x", adapter.ModeQueue).(adapter.ErrUnsupported); !ok {
		t.Error("send while running should be unsupported")
	}
	waitPhase(t, c.dir, Finished)
	if obs, _ := c.Observe(ctx); obs.State != decide.Idle || obs.TurnCompletedAt.IsZero() {
		t.Fatalf("expected idle after success: %+v", obs)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "got-prompt")); string(got) != "first turn" {
		t.Errorf("prompt = %q", got)
	}
	if err := c.Send(ctx, "second turn", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	waitPhase(t, c.dir, Finished)
	args, _ := os.ReadFile(argsFile)
	if !strings.Contains(string(args), "--resume 00000000-0000-4000-8000-000000000001") || !strings.Contains(string(args), "--model sonnet") {
		t.Errorf("args = %s", args)
	}
}

func claudeWeeklyLimit(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/claude-weekly-limit.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func TestClaudeErrorClassification(t *testing.T) {
	weekly := claudeWeeklyLimit(t)
	for _, tc := range []struct {
		out  string
		exit string
		want decide.ErrorClass
	}{
		{weekly, "0", decide.ErrRateLimit},
		{claudeLimited, "1", decide.ErrRateLimit},
		{claudeProseOnly, "1", decide.ErrUnknown},
		{claudeForbidden, "1", decide.ErrRestricted},
		{claudeRefused, "1", decide.ErrRefused},
		{claudeRefusedQuietly, "0", decide.ErrRefused},
		{claudeForbiddenAfterAuthSubtype, "1", decide.ErrRestricted},
		{"not json at all: usage limit", "1", decide.ErrUnknown},
	} {
		dir := t.TempDir()
		c := NewClaude(config.Claude{CLI: fakeCLI(t, "echo '"+tc.out+"'; exit "+tc.exit), Workdir: dir}, filepath.Join(dir, "target"))
		if err := c.Send(context.Background(), "go", adapter.ModeAuto); err != nil {
			t.Fatal(err)
		}
		waitPhase(t, c.dir, Finished)
		obs, _ := c.Observe(context.Background())
		if tc.out == weekly && (obs.ResetsAt.Unix() != 1900000000 || !obs.TurnCompletedAt.IsZero()) {
			t.Errorf("weekly reset or completion %+v", obs)
		}
		if obs.State != decide.Error || obs.ErrorClass != tc.want {
			t.Errorf("%s: %+v want %s", tc.out[:20], obs, tc.want)
		}
	}
}

func TestStopKillsTurnAndCrashIsUnknown(t *testing.T) {
	dir := t.TempDir()
	c := NewClaude(config.Claude{CLI: fakeCLI(t, "sleep 30"), Workdir: dir}, filepath.Join(dir, "target"))
	if err := c.Send(context.Background(), "go", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	waitPhase(t, c.dir, Running)
	if err := c.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, _ := c.dir.Status()
		if st.Phase != Running {
			if obs, _ := c.Observe(context.Background()); obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown {
				t.Errorf("after stop: %+v", obs)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("turn still running after stop")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

const codexOK = `{"type":"thread.started","thread_id":"00000000-0000-4000-8000-0000000000c1"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"done"}}
{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":2}}`

const codexFailedProse = `{"type":"thread.started","thread_id":"t"}
{"type":"turn.started"}
{"type":"turn.failed","error":{"message":"You've hit your usage limit (429)"}}`

const codexFailedCoded = `{"type":"thread.started","thread_id":"t"}
{"type":"error","message":"x","code":"rate_limit_exceeded"}
{"type":"turn.failed","error":{"message":"x","code":"usage_limit_reached"}}`

const codexWithHookWarning = `{"type":"thread.started","thread_id":"00000000-0000-7000-8000-0000000000c2"}
{"type":"item.completed","item":{"id":"item_0","type":"error","message":"example hook warning"}}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"OK"}}
{"type":"turn.completed","usage":{"input_tokens":21000,"cached_input_tokens":13000,"cache_write_input_tokens":0,"output_tokens":5,"reasoning_output_tokens":0}}`

func TestParseCodexEventsRestricted(t *testing.T) {
	for _, events := range []string{
		`{"type":"thread.started","thread_id":"t"}` + "\n" + `{"type":"turn.failed","error":{"message":"example","status":403}}`,
		`{"type":"thread.started","thread_id":"t"}` + "\n" + `{"type":"turn.failed","error":{"message":"example","code":"permission_denied"}}`,
	} {
		if o := ParseCodexEvents([]byte(events)); !o.Failed || o.Class != decide.ErrRestricted {
			t.Errorf("%s: %+v", events, o)
		}
	}
	for _, events := range []string{
		`{"type":"thread.started","thread_id":"t"}` + "\n" + `{"type":"turn.failed","error":{"message":"example","code":"cyberPolicy"}}`,
		`{"type":"thread.started","thread_id":"t"}` + "\n" + `{"type":"error","message":"example","code":"misalignmentPolicyViolation"}` + "\n" + `{"type":"turn.failed","error":{"message":"example","code":"usage_limit_reached"}}`,
		`{"type":"thread.started","thread_id":"t"}` + "\n" + `{"type":"turn.failed","error":{"message":"example","code":"rate_limit_exceeded","type":"policy","status":429}}`,
	} {
		if o := ParseCodexEvents([]byte(events)); !o.Failed || o.Class != decide.ErrRefused {
			t.Errorf("%s: %+v", events, o)
		}
	}
	if o := ParseCodexEvents([]byte(`{"type":"thread.started","thread_id":"t"}` + "\n" + `{"type":"error","message":"example","code":"usage_limit_reached"}` + "\n" + `{"type":"turn.failed","error":{"message":"example","status":403}}`)); o.Class != decide.ErrRestricted {
		t.Errorf("a later restriction must replace an earlier limit: %+v", o)
	}
	refusedInProse := `{"type":"thread.started","thread_id":"t"}` + "\n" + `{"type":"turn.failed","error":{"message":"I can't help with that request."}}`
	if o := ParseCodexEvents([]byte(refusedInProse)); !o.Failed || o.Class != decide.ErrUnknown {
		t.Errorf("prose: %+v", o)
	}
}

func TestParseCodexEventsIgnoresErrorItems(t *testing.T) {
	o := ParseCodexEvents([]byte(codexWithHookWarning))
	if !o.Completed || o.Failed || o.ThreadID == "" {
		t.Errorf("%+v", o)
	}
}

func TestParseCodexEvents(t *testing.T) {
	o := ParseCodexEvents([]byte(codexOK))
	if !o.Completed || o.Failed || o.ThreadID != "00000000-0000-4000-8000-0000000000c1" {
		t.Errorf("ok: %+v", o)
	}
	if o := ParseCodexEvents([]byte(codexFailedProse)); !o.Failed || o.Class != decide.ErrUnknown {
		t.Errorf("prose: %+v", o)
	}
	if o := ParseCodexEvents([]byte(codexFailedCoded)); !o.Failed || o.Class != decide.ErrRateLimit {
		t.Errorf("coded: %+v", o)
	}
}

func TestCodexResumeArgs(t *testing.T) {
	dir := t.TempDir()
	c := NewCodex(config.Codex{CLI: "codex", Workdir: dir, Model: "gpt-5.5-codex", Sandbox: "workspace-write"}, filepath.Join(dir, "target"))
	if got := strings.Join(c.Args(), " "); got != "codex exec --json -m gpt-5.5-codex -s workspace-write -" {
		t.Errorf("fresh args = %q", got)
	}
	c.dir.SaveSession("sess-1")
	if got := strings.Join(c.Args(), " "); got != `codex exec resume --json -m gpt-5.5-codex -c sandbox_mode="workspace-write" sess-1 -` {
		t.Errorf("resume args = %q", got)
	}
}

func TestCodexTurn(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "events")
	os.WriteFile(out, []byte(codexOK), 0o600)
	c := NewCodex(config.Codex{CLI: fakeCLI(t, "cat > /dev/null; cat "+out), Workdir: dir}, filepath.Join(dir, "target"))
	if err := c.Send(context.Background(), "go", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	waitPhase(t, c.dir, Finished)
	if obs, _ := c.Observe(context.Background()); obs.State != decide.Idle {
		t.Errorf("%+v", obs)
	}
	if c.dir.Session() != "00000000-0000-4000-8000-0000000000c1" {
		t.Errorf("session = %q", c.dir.Session())
	}
}

const fakeAppServer = `while IFS= read -r line; do
  case "$line" in
    *'"id":1'*) echo '{"id":1,"result":{"userAgent":"fake"}}' ;;
    *'"id":2'*) echo '{"id":2,"result":{"ordinaryUsageAllowed":false,"rateLimits":{"rateLimitReachedType":"rate_limit_reached","primary":{"usedPercent":100,"windowDurationMins":10080,"resetsAt":1794393286}}}}' ;;
  esac
done`

func TestReadCodexLimitsSpeaksTheAppServerProtocol(t *testing.T) {
	l, err := readCodexLimits(context.Background(), fakeCLI(t, fakeAppServer), nil)
	if err != nil || !l.Blocked || l.ReachedType != "rate_limit_reached" || l.ResetsAt.Unix() != 1794393286 {
		t.Fatalf("%+v %v", l, err)
	}
	if _, err := readCodexLimits(context.Background(), fakeCLI(t, "exit 1"), nil); err == nil {
		t.Error("a CLI without app-server must be an error, not a limit")
	}
}

const codexLimitProse = `{"type":"thread.started","thread_id":"00000000-0000-7000-8000-0000000000c3"}
{"type":"turn.started"}
{"type":"error","message":"Example usage limit message, try again later."}
{"type":"turn.failed","error":{"message":"Example usage limit message, try again later."}}`

func TestCodexTurnLimitClassifiedFromAppServerNotProse(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "events")
	os.WriteFile(out, []byte(codexLimitProse), 0o600)
	c := NewCodex(config.Codex{CLI: fakeCLI(t, "cat > /dev/null; cat "+out+"; exit 1"), Workdir: dir}, filepath.Join(dir, "target"))
	if err := c.Send(context.Background(), "go", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	waitPhase(t, c.dir, Finished)
	reset := time.Unix(1794393286, 0).UTC()
	defer func(orig func(context.Context, string, []string) (CodexLimits, error)) { ReadCodexLimits = orig }(ReadCodexLimits)
	ReadCodexLimits = func(context.Context, string, []string) (CodexLimits, error) {
		return CodexLimits{Blocked: true, ReachedType: "rate_limit_reached", ResetsAt: reset}, nil
	}
	if obs, _ := c.Observe(context.Background()); obs.ErrorClass != decide.ErrRateLimit || !obs.ResetsAt.Equal(reset) {
		t.Errorf("blocked snapshot: %+v", obs)
	}
	ReadCodexLimits = func(context.Context, string, []string) (CodexLimits, error) { return CodexLimits{}, nil }
	if obs, _ := c.Observe(context.Background()); obs.ErrorClass != decide.ErrUnknown {
		t.Errorf("allowed snapshot must leave the prose failure unknown: %+v", obs)
	}
}

func TestAccountEnvironmentOnFreshAndResumedTurns(t *testing.T) {
	for _, kind := range []string{"claude", "codex"} {
		t.Run(kind, func(t *testing.T) {
			key := "CLAUDE_CONFIG_DIR"
			output := claudeOK
			if kind == "codex" {
				key, output = "CODEX_HOME", codexOK
			}
			t.Setenv(key, "/fictional/default")
			t.Setenv("KEEPGOING_TEST_INHERITED", "parent")
			for _, account := range []string{"account-a", "account-b"} {
				dir := t.TempDir()
				accountPath := "/fictional/" + account + " with spaces"
				cli := fakeCLI(t, `test "$`+key+`" = '`+accountPath+`' || exit 1
 test "$KEEPGOING_TEST_INHERITED" = parent || exit 2
 cat > /dev/null
 printf '%s\n' "$@" > args
 echo '`+output+`'`)
				env := map[string]string{key: accountPath}
				var a adapter.Adapter
				target := filepath.Join(dir, "target")
				if kind == "claude" {
					a = NewClaude(config.Claude{CLI: cli, Workdir: dir, Env: env}, target)
				} else {
					a = NewCodex(config.Codex{CLI: cli, Workdir: dir, Env: env}, target)
				}
				for turn := 0; turn < 2; turn++ {
					if err := a.Send(context.Background(), "go", adapter.ModeAuto); err != nil {
						t.Fatal(err)
					}
					st := waitPhase(t, Dir(target), Finished)
					if st.ExitCode != 0 {
						t.Fatalf("%s turn %d used wrong environment: exit %d", account, turn, st.ExitCode)
					}
					if obs, err := a.Observe(context.Background()); err != nil || obs.State != decide.Idle {
						t.Fatalf("observation: %+v %v", obs, err)
					}
				}
				args, err := os.ReadFile(filepath.Join(dir, "args"))
				if err != nil || !strings.Contains(string(args), "resume") {
					t.Fatalf("second turn did not resume: %s %v", args, err)
				}
				record, err := os.ReadFile(filepath.Join(target, "run.json"))
				if err != nil || strings.Contains(string(record), accountPath) {
					t.Fatalf("environment leaked into turn metadata: %s %v", record, err)
				}
			}
			if os.Getenv(key) != "/fictional/default" {
				t.Fatal("parent account changed")
			}
		})
	}
}

func TestCodexLimitCheckUsesTurnAccount(t *testing.T) {
	t.Setenv("CODEX_HOME", "/fictional/default")
	cli := fakeCLI(t, `test "$CODEX_HOME" = /fictional/account-b || exit 2
if [ "$1" = app-server ]; then
`+fakeAppServer+`
else
cat > /dev/null
 echo '`+codexLimitProse+`'
 exit 1
fi`)
	dir := t.TempDir()
	c := NewCodex(config.Codex{CLI: cli, Workdir: dir, Env: map[string]string{"CODEX_HOME": "/fictional/account-b"}}, filepath.Join(dir, "target"))
	if err := c.Send(context.Background(), "go", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	waitPhase(t, c.dir, Finished)
	obs, err := c.Observe(context.Background())
	if err != nil || obs.ErrorClass != decide.ErrRateLimit || obs.ResetsAt.IsZero() {
		t.Fatalf("limit check used wrong account: %+v %v", obs, err)
	}
}

func TestReadCodexModelsListsWhatCodexOffers(t *testing.T) {
	server := `read -r a
printf '%s\n' '{"id":1,"result":{}}'
read -r b
read -r c
case "$c" in *model/list*) ;; *) exit 3 ;; esac
printf '%s\n' '{"id":2,"result":{"data":[{"model":"gpt-6.3-astra","displayName":"GPT-6.3-Astra","hidden":false,"supportedReasoningEfforts":[{"reasoningEffort":"low","description":""},{"reasoningEffort":"medium","description":""}]},{"model":"gpt-example-hidden","displayName":"Hidden","hidden":true,"supportedReasoningEfforts":[]}],"nextCursor":null}}'
read -r d`
	got, err := readCodexModels(context.Background(), fakeCLI(t, server), nil)
	if err != nil || len(got) != 1 || got[0].Model != "gpt-6.3-astra" || !slices.Equal(got[0].Efforts, []string{"low", "medium"}) {
		t.Fatalf("models = %+v, %v", got, err)
	}
	if _, err := readCodexModels(context.Background(), fakeCLI(t, "exit 1"), nil); err == nil {
		t.Fatal("a program that answers nothing gave models")
	}
}

func TestResumeLimitedBindsTheFailureToItsSession(t *testing.T) {
	const session = "00000000-0000-4000-8000-000000000001"
	for _, agent := range []string{"claude", "codex"} {
		t.Run(agent, func(t *testing.T) {
			dir := t.TempDir()
			out := `{"type":"rate_limit_event","rate_limit_info":{"rateLimitType":"seven_day_first","status":"rejected"}}` + "\n" + claudeLimited
			if agent == "codex" {
				out = `{"type":"thread.started","thread_id":"` + session + `"}` + "\n" + `{"type":"turn.failed","error":{"code":"usage_limit_reached"}}`
			}
			cli := fakeCLI(t, `echo "$@" >> args
cat > input
echo '`+out+`'`)
			newRunner := func(model string) *Headless {
				target := filepath.Join(dir, "target")
				if agent == "codex" {
					return NewCodex(config.Codex{CLI: cli, Workdir: dir, Model: model, Sandbox: "workspace-write"}, target)
				}
				return NewClaude(config.Claude{CLI: cli, Workdir: dir, Model: model}, target)
			}
			first := newRunner("first")
			ctx := context.Background()
			if err := first.Send(ctx, "initial", adapter.ModeAuto); err != nil {
				t.Fatal(err)
			}
			turn := waitPhase(t, first.dir, Finished).Record.StartedAt
			if err := first.dir.SaveSession(session); err != nil {
				t.Fatal(err)
			}
			second := newRunner("second")
			yes := func([]string) bool { return true }
			if second.ResumeLimited(ctx, "wrong", "other", turn, yes) == nil || second.ResumeLimited(ctx, "wrong", session, turn.Add(time.Second), yes) == nil || second.ResumeLimited(ctx, "wrong", session, turn, func([]string) bool { return false }) == nil {
				t.Fatal("resumed without matching session, turn and permission")
			}
			if err := second.ResumeLimited(ctx, "continue", session, turn, yes); err != nil {
				t.Fatal(err)
			}
			waitPhase(t, second.dir, Finished)
			if second.ResumeLimited(ctx, "twice", session, turn, yes) == nil {
				t.Fatal("used a failed turn twice")
			}
			b, err := os.ReadFile(filepath.Join(dir, "args"))
			args := strings.Split(strings.TrimSpace(string(b)), "\n")
			if err != nil || len(args) != 2 || !strings.Contains(args[1], session) || !strings.Contains(args[1], "resume") || !strings.Contains(args[1], "second") {
				t.Fatalf("args %q %v", b, err)
			}
		})
	}
}

func TestHeadlessLimitScopeAndConflictingTurn(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	orig := ReadCodexLimits
	defer func() { ReadCodexLimits = orig }()
	ReadCodexLimits = func(context.Context, string, []string) (CodexLimits, error) {
		return CodexLimits{Blocked: true, Windows: []LimitWindow{{Name: "primary", UsedPercent: 100}}}, nil
	}
	for _, kind := range []string{"claude", "codex"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			cli := fakeCLI(t, "exit 1")
			h := NewClaude(config.Claude{CLI: cli, Workdir: dir}, dir)
			body := `{"type":"rate_limit_event","rate_limit_info":{"status":" rejected ","rateLimitType":" five_hour ","resetsAt":1900000000}}` + "\n" + claudeLimited
			mixed := claudeRefused + "\n" + body
			if kind == "codex" {
				h = NewCodex(config.Codex{CLI: cli, Workdir: dir}, dir)
				body = `{"type":"thread.started","thread_id":"` + id + `"}` + "\n" + `{"type":"turn.failed","error":{"status":429}}`
				mixed = strings.Replace(body, id, "00000000-0000-4000-8000-000000000002", 1) + "\n" + strings.Split(body, "\n")[0]
			}
			for name, b := range map[string]string{"run.json": `{"startedAt":"2030-01-03T11:01:00Z"}`, "exit": "1", "stdout": body, "session": id} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(b), 0600); err != nil {
					t.Fatal(err)
				}
			}
			obs, err := h.ObserveForLaneMoves(context.Background())
			if err != nil || obs.ErrorClass != decide.ErrRateLimit || !obs.LimitWindow.AllModels() {
				t.Errorf("scope %+v %v", obs, err)
			}
			if kind == "claude" {
				if err := os.WriteFile(filepath.Join(dir, "stdout"), []byte(claudeLimited), 0600); err != nil {
					t.Fatal(err)
				}
				scoped, err := h.ObserveForLaneMoves(t.Context())
				if err != nil || !scoped.MoveLoginBlocked {
					t.Error("missing window did not hold the login")
				}
				opus := `{"type":"rate_limit_event","rate_limit_info":{"rateLimitType":"seven_day_opus","status":"rejected"}}` + "\n"
				sonnet := strings.Replace(opus, "opus", "sonnet", 1)
				for _, events := range []string{opus + sonnet, sonnet + opus} {
					if err := os.WriteFile(filepath.Join(dir, "stdout"), []byte(events+claudeLimited), 0600); err != nil {
						t.Fatal(err)
					}
					scoped, err := h.ObserveForLaneMoves(t.Context())
					if err != nil || !slices.Equal(scoped.MoveWindows, []string{"seven_day_opus", "seven_day_sonnet"}) {
						t.Error("lost a rejected window", err)
					}
				}
			}
			conflict := strings.Replace(body, `"api_error_status":429`, `"api_error_status":429,"api_error":"connection_error"`, 1)
			if kind == "codex" {
				conflict = strings.Replace(body, `"status":429`, `"code":"usage_limit_reached","type":"connection_error"`, 1)
			}
			for _, stream := range []string{mixed, conflict} {
				if err := os.WriteFile(filepath.Join(dir, "stdout"), []byte(stream), 0600); err != nil {
					t.Fatal(err)
				}
				called := false
				if err := h.ResumeLimited(context.Background(), "continue", id, time.Date(2030, 1, 3, 11, 1, 0, 0, time.UTC), func([]string) bool { called = true; return false }); err == nil || called {
					t.Error("accepted conflicting stream")
				}
			}
		})
	}
}

func TestFreshLaneRequiresEmptyTurnAndLastCheck(t *testing.T) {
	dir := t.TempDir()
	cli := fakeCLI(t, `echo "$@" > args
cat > input`)
	h := NewClaude(config.Claude{CLI: cli, Workdir: dir, Model: "example"}, filepath.Join(dir, "turn"))
	calls := 0
	if err := h.StartFreshLane(t.Context(), "example", func() bool { calls++; return false }); err == nil || calls != 1 {
		t.Fatal(err, calls)
	}
	if _, err := os.Stat(filepath.Join(dir, "args")); !os.IsNotExist(err) {
		t.Fatal("started before permission")
	}
	allow := func() bool { return true }
	if err := h.StartFreshLane(t.Context(), "original task", allow); err != nil {
		t.Fatal(err)
	}
	waitPhase(t, h.dir, Finished)
	if b, err := os.ReadFile(filepath.Join(dir, "args")); err != nil || strings.Contains(string(b), "resume") {
		t.Fatal("resumed", err)
	}
	if err := h.StartFreshLane(t.Context(), "again", allow); err == nil {
		t.Fatal("reused turn")
	}
}
