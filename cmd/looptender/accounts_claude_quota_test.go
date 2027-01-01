package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/routeplan"
	"github.com/looptender/looptender/internal/testexec"
)

func claudeQuotaFixture(data ...string) string {
	ids := []string{"quota-init", "quota-hooks", "quota-usage"}
	var out strings.Builder
	for i, value := range data {
		out.WriteString(`{"type":"control_response","response":{"subtype":"success","request_id":"` + ids[i] + `","response":` + value + "}}\n")
	}
	return out.String()
}

func TestClaudeQuotaOwnedProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix process fixture; control/parser tests are portable")
	}
	for _, mode := range []string{"reading", "unverified-wrapper", "timeout", "wrong-id", "oversize"} {
		t.Run(mode, func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			cli := filepath.Join(dir, "claude-fixture")
			script := `#!/bin/sh
[ "$FIXTURE_MODE" = timeout ] && sleep 0.2
[ "$CLAUDE_CONFIG_DIR" = "$EXPECTED_HOME" ] || exit 21
[ "$PWD" = "$EXPECTED_WORK" ] || exit 22
[ "$BB_THREAD_ID" = thr_example_owner ] || exit 23
printf '%s\n' "$@" > "$EXPECTED_WORK/argv"
IFS= read -r init || exit 24
[ "$init" = '{"request":{"hooks":{},"mcpServers":{},"subtype":"initialize"},"request_id":"quota-init","type":"control_request"}' ] || exit 25
if [ "$FIXTURE_MODE" = timeout ]; then : > "$EXPECTED_WORK/parked"; IFS= read -r unexpected; exit 26; fi
if [ "$FIXTURE_MODE" = oversize ]; then i=0; while [ "$i" -lt 7000 ]; do printf '%s' 'fictional-private'; i=$((i+1)); done; exit 27; fi
if [ "$FIXTURE_MODE" = wrong-id ]; then printf '%s\n' '{"type":"control_response","response":{"subtype":"success","request_id":"other","response":{}}}'; IFS= read -r unexpected; exit 28; fi
printf '%s\n' '{"type":"control_response","response":{"subtype":"success","request_id":"quota-init","response":{"claude_code_version":"2.1.326","hooks_applied":true,"session_state":"idle"}}}'
IFS= read -r hooks || exit 29
[ "$hooks" = '{"request":{"subtype":"get_hooks_listing"},"request_id":"quota-hooks","type":"control_request"}' ] || exit 30
printf '%s\n' '{"type":"control_response","response":{"subtype":"success","request_id":"quota-hooks","response":{"policy":{"allDisabled":true,"policyHookCount":0}}}}'
IFS= read -r usage || exit 31
[ "$usage" = '{"request":{"skip_behaviors":true,"subtype":"get_usage"},"request_id":"quota-usage","type":"control_request"}' ] || exit 32
printf '%s\n' '{"type":"control_response","response":{"subtype":"success","request_id":"quota-usage","response":{"rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":42}},"behaviors":null}}}'
IFS= read -r unexpected
printf '%s\n' "$unexpected" > "$EXPECTED_WORK/unexpected"
exit 33
`
			testexec.Script(t, cli, script)
			var ctx context.Context
			var fired func() time.Time
			if mode == "timeout" {
				ctx, fired = deadlineAfterFile(t, filepath.Join(dir, "parked"), 100*time.Millisecond)
			} else {
				timed, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				ctx = timed
			}
			start := time.Now()
			run := accountClaudeQuotaProcess
			if mode == "unverified-wrapper" {
				run = accountClaudeQuotaRead
			}
			raw, err := run(ctx, cli, []string{"CLAUDE_CONFIG_DIR=" + dir, "EXPECTED_HOME=" + dir, "EXPECTED_WORK=" + dir, "BB_THREAD_ID=thr_example_owner", "FIXTURE_MODE=" + mode}, dir)
			if fired != nil {
				start = fired()
			}
			if time.Since(start) > 2*time.Second {
				t.Fatal("owned child cleanup exceeded bound")
			}
			if mode == "reading" {
				d, reason := accountClaudeQuotaParse(raw, err)
				if reason != "" || d.Buckets[0].Windows[0].UsedPercent != 42 {
					t.Fatalf("selected context read failed: %s %v", reason, err)
				}
			} else if err == nil || raw != nil {
				t.Fatalf("accepted %s", mode)
			}
			if mode == "timeout" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("timeout lost: %v", err)
			}
			argv, argvErr := os.ReadFile(filepath.Join(dir, "argv"))
			if mode == "unverified-wrapper" {
				if !errors.Is(argvErr, os.ErrNotExist) || err.Error() != "unverified_cli" {
					t.Fatal("unsupported CLI started parked session")
				}
			} else if argvErr != nil || string(argv) != strings.Join(accountClaudeQuotaArgs, "\n")+"\n" {
				t.Fatalf("unexpected launch options: %q %v", argv, argvErr)
			}
			if _, err := os.Stat(filepath.Join(dir, "unexpected")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("child received another request or unbounded graceful shutdown")
			}
		})
	}
}

type fileArmedDeadline struct {
	context.Context
	done  chan struct{}
	fired atomic.Bool
}

func (c *fileArmedDeadline) Done() <-chan struct{} { return c.done }

func (c *fileArmedDeadline) Err() error {
	if c.fired.Load() {
		return context.DeadlineExceeded
	}
	return nil
}

func deadlineAfterFile(t *testing.T, path string, limit time.Duration) (context.Context, func() time.Time) {
	ctx := &fileArmedDeadline{Context: context.Background(), done: make(chan struct{})}
	stop, finished := make(chan struct{}), make(chan time.Time, 1)
	go func() {
		parked := false
		giveUp := time.After(10 * time.Second)
		for !parked {
			if _, err := os.Stat(path); err == nil {
				parked = true
				break
			}
			select {
			case <-stop:
				finished <- time.Time{}
				return
			case <-giveUp:
				ctx.fired.Store(true)
				close(ctx.done)
				finished <- time.Time{}
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
		select {
		case <-stop:
			finished <- time.Time{}
		case <-time.After(limit):
			ctx.fired.Store(true)
			close(ctx.done)
			finished <- time.Now()
		}
	}()
	var once sync.Once
	var at time.Time
	collect := func() {
		once.Do(func() {
			close(stop)
			at = <-finished
		})
	}
	t.Cleanup(collect)
	return ctx, func() time.Time {
		collect()
		if at.IsZero() {
			t.Fatal("the fixture never reached its blocking read, so the deadline did not test one")
		}
		return at
	}
}

const claudeQuotaInit = `{"claude_code_version":"2.1.326","hooks_applied":true,"session_state":"idle","account":{"email":"private@example.com"},"models":["private-model"]}`
const claudeQuotaHooks = `{"policy":{"allDisabled":true,"policyHookCount":0},"hooks":[{"commandText":"fictional private hook"}]}`
const claudeQuotaUsage = `{"rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":0,"resets_at":null},"seven_day":{"utilization":64.5,"resets_at":"2030-01-07T00:00:00Z"}},"session":{"total_cost_usd":999,"model_usage":{"private-model":123}},"subscription_type":"private-plan","behaviors":null}`

func TestClaudeQuotaControlBoundary(t *testing.T) {
	good := claudeQuotaFixture(claudeQuotaInit, claudeQuotaHooks, claudeQuotaUsage)
	for _, tc := range []struct {
		name, response, reason string
		requests               int
	}{
		{"reported", good, "", 3},
		{"ui-invalidation", `{"type":"system","subtype":"ui_invalidate","event":"private-event","session_id":"private-session"}` + "\n" + good, "", 3},
		{"other-system", `{"type":"system","subtype":"init"}` + "\n" + good, "schema_unavailable", 1},
		{"older-version", strings.Replace(good, "2.1.326", "2.1.325", 1), "isolation_unavailable", 1},
		{"much-older-version", strings.Replace(good, "2.1.326", "1.9.999", 1), "isolation_unavailable", 1},
		{"malformed-version", strings.Replace(good, `"2.1.326"`, `"2.1.326-private"`, 1), "isolation_unavailable", 1},
		{"version-not-string", strings.Replace(good, `"2.1.326"`, `2.1326`, 1), "isolation_unavailable", 1},
		{"missing-version", strings.Replace(good, `"claude_code_version":"2.1.326",`, ``, 1), "isolation_unavailable", 1},
		{"newer-signed-build", strings.Replace(good, "2.1.326", "2.1.999", 1), "", 3},
		{"hooks-not-applied", strings.Replace(good, `"hooks_applied":true`, `"hooks_applied":false`, 1), "isolation_unavailable", 1},
		{"active", strings.Replace(good, `"idle"`, `"running"`, 1), "isolation_unavailable", 1},
		{"hooks-enabled", strings.Replace(good, `"allDisabled":true`, `"allDisabled":false`, 1), "isolation_unavailable", 2},
		{"managed-hook", strings.Replace(good, `"policyHookCount":0`, `"policyHookCount":1`, 1), "isolation_unavailable", 2},
		{"unreadable-policy", strings.Replace(good, `"policyHookCount":0`, `"policyHookCount":0,"policyUnreadable":true`, 1), "isolation_unavailable", 2},
		{"missing-policy", strings.Replace(good, `"policyHookCount":0`, `"ignored":0`, 1), "isolation_unavailable", 2},
		{"behavior-output", strings.Replace(good, `"behaviors":null`, `"behaviors":{"private":"transcript"}`, 1), "isolation_unavailable", 3},
		{"missing-skip-proof", strings.Replace(good, `,"behaviors":null`, ``, 1), "isolation_unavailable", 3},
		{"wrong-correlation", strings.Replace(good, `"quota-hooks"`, `"wrong-id"`, 1), "schema_unavailable", 2},
		{"duplicate-key", strings.Replace(good, `"allDisabled":true`, `"allDisabled":false,"allDisabled":true`, 1), "schema_unavailable", 2},
		{"case-alias", strings.Replace(good, `"allDisabled":true`, `"allDisabled":true,"AllDisabled":false`, 1), "isolation_unavailable", 2},
		{"permission-request", `{"type":"control_request","request_id":"private","request":{"subtype":"can_use_tool"}}` + "\n" + good, "schema_unavailable", 1},
		{"model-output", `{"type":"assistant","message":{"content":"private"}}` + "\n" + good, "schema_unavailable", 1},
		{"raw-error", strings.Replace(good, `"subtype":"success"`, `"subtype":"error","error":"private@example.com"`, 1), "status_unavailable", 1},
		{"oversize", strings.Repeat("x", 64<<10) + "\n" + good, "status_unavailable", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent bytes.Buffer
			raw, err := accountClaudeQuotaExchange(strings.NewReader(tc.response), &sent)
			if tc.reason != "" {
				if err == nil || err.Error() != tc.reason || raw != nil {
					t.Fatalf("expected %s, got %q %v", tc.reason, raw, err)
				}
			} else if err != nil || !bytes.Contains(raw, []byte(`"utilization":64.5`)) {
				t.Fatalf("missing minimized reading: %q %v", raw, err)
			}
			lines := bytes.Split(bytes.TrimSpace(sent.Bytes()), []byte{'\n'})
			if len(lines) != tc.requests {
				t.Fatalf("sent %d requests, want %d", len(lines), tc.requests)
			}
			for i, line := range lines {
				var frame struct {
					Type    string `json:"type"`
					Request struct {
						Subtype string `json:"subtype"`
						Skip    *bool  `json:"skip_behaviors"`
					} `json:"request"`
				}
				if json.Unmarshal(line, &frame) != nil || frame.Type != "control_request" || frame.Request.Subtype != []string{"initialize", "get_hooks_listing", "get_usage"}[i] {
					t.Fatalf("unexpected request: %s", line)
				}
				if i == 2 && (frame.Request.Skip == nil || !*frame.Request.Skip) {
					t.Fatal("usage may scan persisted conversations")
				}
			}
			for _, secret := range []string{"private@example.com", "private-model", "private-plan", "fictional private hook", "total_cost_usd", "model_usage", "subscription_type", "behaviors"} {
				if bytes.Contains(raw, []byte(secret)) || (err != nil && strings.Contains(err.Error(), secret)) {
					t.Fatal("unallowlisted provider evidence escaped")
				}
			}
		})
	}
}

func TestClaudeQuotaScopes(t *testing.T) {
	for _, tc := range []struct {
		name, limits, reason string
		rows                 int
		partial              bool
	}{
		{"independent", `{"five_hour":{"utilization":0},"seven_day":{"utilization":64.5},"seven_day_opus":{"utilization":8},"seven_day_sonnet":{"utilization":9},"seven_day_oauth_apps":{"utilization":10}}`, "", 5, false},
		{"missing-percent", `{"five_hour":{"resets_at":null}}`, "schema_unavailable", 0, false},
		{"null-percent", `{"five_hour":{"utilization":null}}`, "schema_unavailable", 0, false},
		{"outside-range", `{"five_hour":{"utilization":101}}`, "schema_unavailable", 0, false},
		{"string-percent", `{"five_hour":{"utilization":"42"}}`, "schema_unavailable", 0, false},
		{"percent-alias", `{"five_hour":{"utilization":42,"Utilization":0}}`, "schema_unavailable", 0, false},
		{"scope-alias", `{"five_hour":{"utilization":42},"Five_Hour":{"utilization":0}}`, "schema_unavailable", 0, false},
		{"reset-invalid", `{"five_hour":{"utilization":42,"resets_at":"private@example.com"}}`, "schema_unavailable", 0, false},
		{"reset-null", `{"five_hour":{"utilization":42,"resets_at":null}}`, "", 1, false},
		{"no-evidence", `{"five_hour":null,"seven_day":null}`, "no_windows", 0, false},
		{"unknown-only", `{"unknown_window":{"utilization":42}}`, "no_windows", 0, false},
		{"partial", `{"five_hour":{"utilization":0},"model_scoped":[{"display_name":"private@example.com","utilization":99}],"extra_usage":{"monthly_limit":20,"currency":"USD"}}`, "", 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, reason := accountClaudeQuotaParse([]byte(`{"rate_limits_available":true,"rate_limits":`+tc.limits+`}`), nil)
			if reason != tc.reason {
				t.Fatalf("want %q, got %q", tc.reason, reason)
			}
			if reason != "" {
				if d != nil {
					t.Fatal("failed parsing retained data")
				}
				return
			}
			if d == nil || len(d.Buckets) != tc.rows || d.Partial != tc.partial {
				t.Fatalf("wrong independent evidence: %+v", d)
			}
			b, _ := json.Marshal(d)
			for _, private := range []string{"private@example.com", "USD", "monthly_limit", "model_scoped"} {
				if bytes.Contains(b, []byte(private)) {
					t.Fatal("private/unsupported data retained")
				}
			}
			if tc.rows == 5 && (d.Buckets[0].Key != "five_hour" || d.Buckets[0].Windows[0].UsedPercent != 0 || d.Buckets[1].Key != "seven_day" || d.Buckets[1].Windows[0].UsedPercent != 64.5) {
				t.Fatal("scope substitution or explicit zero lost")
			}
		})
	}
}

func TestClaudeQuotaPreloadRefusedBeforeLaunch(t *testing.T) {
	for _, key := range []string{"NODE_OPTIONS", "NODE_PATH", "BUN_OPTIONS", "BUN_INSPECT", "DYLD_INSERT_LIBRARIES", "LD_PRELOAD"} {
		t.Run(key, func(t *testing.T) {
			raw, err := accountClaudeQuotaRead(context.Background(), "fictional missing CLI", []string{key + "=fictional-injection", "BB_THREAD_ID=thr_example_owner"}, "")
			if raw != nil || err == nil || err.Error() != "isolation_unavailable" {
				t.Fatal("preload environment admitted", err)
			}
		})
	}
	if !accountClaudeQuotaEnvironment([]string{"CLAUDE_CONFIG_DIR=/example/selected", "CLAUDE_CODE_OAUTH_TOKEN=fictional-token", "BB_THREAD_ID=thr_example_owner"}) {
		t.Fatal("selected auth/caller context rejected")
	}
}

func TestClaudeQuotaRefreshSelectionAndSavedFailure(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "thr_example_owner")
	for _, mode := range []string{"failure", "removed", "executable-replaced", "corrupt-cache"} {
		t.Run(mode, func(t *testing.T) {
			dir, entry := accountFixture(t, "claude-code")
			at := time.Now().UTC().Add(-time.Hour)
			catalog, _ := os.ReadFile(filepath.Join(dir, accounts.FileName))
			calls := 0
			run := func(ctx context.Context, provider, cli string, env []string, cwd string) ([]byte, error) {
				calls++
				if provider != "claude-code" || cli != entry.CLI || cwd != entry.Workdir || !strings.Contains(strings.Join(env, "\n"), "BB_THREAD_ID=thr_example_owner") {
					t.Fatal("selected context/caller provenance changed")
				}
				if _, ok := ctx.Deadline(); !ok {
					t.Fatal("unbounded read")
				}
				return []byte(claudeQuotaUsage), nil
			}
			v, err := accountQuotaRefresh(context.Background(), dir, entry.ID, nil, run, os.Environ(), func() time.Time { return at })
			if err != nil || v.State != "reported" || v.Freshness != "provider_unknown" || v.ObservedAt != nil || v.RetrievedAt == nil || !v.RetrievedAt.Equal(at) {
				t.Fatalf("missing isolated selected reading: %+v %v", v, err)
			}
			after, _ := os.ReadFile(filepath.Join(dir, accounts.FileName))
			if !bytes.Equal(catalog, after) {
				t.Fatal("read changed catalog")
			}
			path := filepath.Join(dir, accounts.ClaudeQuotaName)
			before, _ := os.ReadFile(path)
			calls = 0
			if mode == "corrupt-cache" {
				before = bytes.ReplaceAll(before, []byte(`"usedPercent":0`), []byte(`"usedPercent":null`))
				if err := os.WriteFile(path, before, 0600); err != nil {
					t.Fatal(err)
				}
			}
			run = func(context.Context, string, string, []string, string) ([]byte, error) {
				calls++
				if mode == "failure" {
					return nil, context.DeadlineExceeded
				}
				if mode == "removed" {
					if err := accounts.Update(dir, func(f *accounts.File) error { f.Entries = []accounts.Entry{}; return nil }); err != nil {
						t.Fatal(err)
					}
				}
				if mode == "executable-replaced" {
					if err := os.Rename(entry.CLI, entry.CLI+".old"); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(entry.CLI, []byte("fictional changed executable"), 0700); err != nil {
						t.Fatal(err)
					}
				}
				return []byte(claudeQuotaUsage), nil
			}
			v, err = accountQuotaRefresh(context.Background(), dir, entry.ID, nil, run, os.Environ(), func() time.Time { return at.Add(time.Hour) })
			if mode == "failure" {
				if err != nil || v.FailedRefreshReason != "timeout" || !v.RetrievedAt.Equal(at) || v.Freshness != "provider_unknown" {
					t.Fatal("failure changed original evidence", v, err)
				}
				return
			}
			after, _ = os.ReadFile(path)
			if err == nil || !bytes.Equal(before, after) || (mode == "corrupt-cache" && calls != 0) {
				t.Fatal("stale/damaged evidence published or queried", err, calls)
			}
		})
	}
}

func TestClaudeQuotaStagedAdmission(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix executable fixture")
	}
	for _, mode := range []string{"replace", "invalid", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			staging := t.TempDir()
			t.Setenv("TMPDIR", staging)
			source := filepath.Join(dir, "selected")
			marker := filepath.Join(dir, "ran-unverified")
			testexec.Script(t, source, "#!/bin/sh\nprintf verified")
			original, err := os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			digest := fmt.Sprintf("%x", sha256.Sum256(original))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "invalid" {
				digest = strings.Repeat("0", 64)
			}
			if mode == "cancel" {
				cancel()
			}
			image, cleanup, err := accountClaudeQuotaStage(ctx, source, digest)
			if mode != "replace" {
				if err == nil {
					cleanup()
					t.Fatal("admitted invalid/cancelled image")
				}
				if image != "" {
					t.Fatal("returned failed admission image")
				}
				entries, readErr := os.ReadDir(staging)
				if readErr != nil || len(entries) != 0 {
					t.Fatalf("failed admission retained staging: %v %v", entries, readErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			info, err := os.Stat(image)
			if err != nil || info.Mode().Perm() != 0500 {
				t.Fatalf("image mode: %v %v", info, err)
			}
			info, err = os.Stat(filepath.Dir(image))
			if err != nil || info.Mode().Perm() != 0700 {
				t.Fatalf("directory mode: %v %v", info, err)
			}
			if err := os.Rename(source, source+".old"); err != nil {
				t.Fatal(err)
			}
			testexec.Script(t, source, "#!/bin/sh\nprintf unverified > '"+marker+"'")
			out, err := exec.Command(image).Output()
			if err != nil || string(out) != "verified" {
				t.Fatalf("staged launch: %q %v", out, err)
			}
			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("replacement executed")
			}
			cleanup()
			if _, err := os.Stat(filepath.Dir(image)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("staged image retained")
			}
		})
	}
}

func TestClaudeQuotaExchangeChecksHoldForAnySignedVersion(t *testing.T) {
	for _, version := range []string{"2.1.326", "2.1.341", "2.2.0", "3.0.0"} {
		good := strings.Replace(claudeQuotaFixture(claudeQuotaInit, claudeQuotaHooks, claudeQuotaUsage), "2.1.326", version, 1)
		for name, bad := range map[string]string{
			"hooks-not-applied": strings.Replace(good, `"hooks_applied":true`, `"hooks_applied":false`, 1),
			"claimed":           strings.Replace(good, `"idle"`, `"running"`, 1),
			"hooks-enabled":     strings.Replace(good, `"allDisabled":true`, `"allDisabled":false`, 1),
			"managed-hook":      strings.Replace(good, `"policyHookCount":0`, `"policyHookCount":1`, 1),
			"behaviors":         strings.Replace(good, `"behaviors":null`, `"behaviors":{"private":"transcript"}`, 1),
			"model-output":      `{"type":"assistant","message":{"content":"private"}}` + "\n" + good,
			"permission":        `{"type":"control_request","request_id":"private","request":{"subtype":"can_use_tool"}}` + "\n" + good,
			"other-system":      `{"type":"system","subtype":"init"}` + "\n" + good,
		} {
			var sent bytes.Buffer
			if raw, err := accountClaudeQuotaExchange(strings.NewReader(bad), &sent); err == nil || raw != nil {
				t.Errorf("%s %s accepted", version, name)
			}
		}
		var sent bytes.Buffer
		if raw, err := accountClaudeQuotaExchange(strings.NewReader(good), &sent); err != nil || raw == nil {
			t.Errorf("%s refused: %v", version, err)
		}
	}
}

func TestClaudeSignatureDetails(t *testing.T) {
	good := "Executable=/private/example/claude\nIdentifier=com.anthropic.claude-code\nFormat=Mach-O thin (arm64)\nCodeDirectory v=20500 size=611813 flags=0x10000(runtime) hashes=19108+7 location=embedded\nAuthority=Developer ID Application: Example (Q6L2SF6YDW)\nTeamIdentifier=Q6L2SF6YDW\n"
	if !accountClaudeSignatureDetails(good) {
		t.Fatal("signed hardened build refused")
	}
	for name, bad := range map[string]string{
		"no-runtime":     strings.Replace(good, "flags=0x10000(runtime)", "flags=0x0(none)", 1),
		"adhoc":          strings.Replace(good, "flags=0x10000(runtime)", "flags=0x2(adhoc)", 1),
		"other-team":     strings.Replace(good, "TeamIdentifier=Q6L2SF6YDW", "TeamIdentifier=EXAMPLE123", 1),
		"no-team":        strings.Replace(good, "TeamIdentifier=Q6L2SF6YDW\n", "TeamIdentifier=not set\n", 1),
		"other-id":       strings.Replace(good, "Identifier=com.anthropic.claude-code", "Identifier=com.example.claude-code", 1),
		"prefixed-id":    strings.Replace(good, "Identifier=com.anthropic.claude-code", "Identifier=com.anthropic.claude-code.example", 1),
		"malformed-flag": strings.Replace(good, "flags=0x10000(runtime)", "flags=0xZZ(runtime)", 1),
		"empty":          "",
	} {
		if accountClaudeSignatureDetails(bad) {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestClaudeCodesignRefusesWhatAnthropicDidNotSign(t *testing.T) {
	if runtime.GOOS != "darwin" {
		if err := accountClaudeCodesign(context.Background(), "/bin/sh"); err == nil || err.Error() != "unverified_cli" {
			t.Fatalf("verified on a platform without a verifier: %v", err)
		}
		return
	}
	dir := t.TempDir()
	platform := filepath.Join(dir, "platform")
	raw, err := os.ReadFile("/bin/ls")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(platform, raw, 0o700); err != nil {
		t.Fatal(err)
	}
	adhoc := filepath.Join(dir, "adhoc")
	if err := os.WriteFile(adhoc, raw, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", "--identifier", "com.anthropic.claude-code", "--options", "runtime", adhoc).CombinedOutput(); err != nil {
		t.Fatalf("ad-hoc fixture: %v %s", err, out)
	}
	script := filepath.Join(dir, "script")
	testexec.Script(t, script, "#!/bin/sh\n")
	for _, path := range []string{platform, adhoc, script, filepath.Join(dir, "absent")} {
		if err := accountClaudeCodesign(context.Background(), path); err == nil || err.Error() != "unverified_cli" {
			t.Errorf("%s verified: %v", filepath.Base(path), err)
		}
	}
}

func TestClaudeVersionMinimum(t *testing.T) {
	for version, want := range map[string]bool{"2.1.326": true, "2.1.341": true, "2.2.0": true, "10.0.0": true, "2.1.325": false, "2.0.999": false, "1.99.999": false, "2.1": false, "2.1.326.1": false, "v2.1.326": false, "": false} {
		if got := accountClaudeVersionSupported(version); got != want {
			t.Errorf("%q: %v, want %v", version, got, want)
		}
	}
}

func TestClaudeSignatureRequirementIsExact(t *testing.T) {
	want := `anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and certificate leaf[subject.OU] = "Q6L2SF6YDW" and identifier "com.anthropic.claude-code"`
	if accountClaudeSignatureRequirement != want {
		t.Fatalf("requirement changed: %s", accountClaudeSignatureRequirement)
	}
}

func TestClaudeQuotaModelWeeks(t *testing.T) {
	const reply = `{"rate_limits_available":true,"rate_limits":{"five_hour":null,"seven_day":{"utilization":60,"utilization_precise":59.6,"resets_at":"2030-01-08T22:00:00Z","limit_dollars":12345,"locked_reason":null},"seven_day_opus":null,"seven_day_sonnet":null,"seven_day_oauth_apps":{"utilization":100},"limits":[
 {"kind":"weekly_all","group":"weekly","percent":60,"percent_precise":59.6,"resets_at":"2030-01-08T22:00:00+00:00","severity":"warning","is_active":false,"scope":null},
 {"kind":"weekly_scoped","group":"weekly","percent":100,"percent_precise":100,"resets_at":"2030-01-08T22:00:00+00:00","severity":"critical","is_active":true,"scope":{"model":{"display_name":" Fable ","id":null},"surface":null},"scope_key":"private-example"},
 {"kind":"weekly_scoped","group":"weekly","percent":32,"scope":{"model":{"display_name":"Example Next 3.5"}}}],
 "model_scoped":[{"display_name":"Fable","utilization":100,"resets_at":"2030-01-08T22:00:00Z"}],"extra_usage":{"spend":12345},"pace":{},"seven_day_breakdown":{"private-example":1},"promo_credits":{},"future":true}}`
	d, reason := accountClaudeQuotaParse([]byte(reply), nil)
	if reason != "" || d == nil || d.Partial || !accounts.ValidQuotaDetails(d) {
		t.Fatalf("%+v %s", d, reason)
	}
	windows := accounts.ClaudeWindows(d)
	if len(windows) != 4 || windows[0].Key != "seven_day" || windows[0].UsedPercent != 60 || windows[1].Key != "seven_day_oauth_apps" || windows[1].Model != "" || windows[2].Model != "Fable" || windows[2].UsedPercent != 100 || windows[2].ResetsAt == nil || windows[3].Model != "Example Next 3.5" {
		t.Fatal(windows)
	}
	raw, err := json.Marshal(d)
	if err != nil || bytes.Contains(raw, []byte("private-example")) || bytes.Contains(raw, []byte("12345")) {
		t.Fatal("unrelated data retained")
	}
	readAt := time.Date(2030, 1, 7, 12, 0, 0, 0, time.UTC)
	dir, entry := accountFixture(t, "claude-code")
	view, err := accountQuotaRefresh(context.Background(), dir, entry.ID, nil, func(context.Context, string, string, []string, string) ([]byte, error) { return []byte(reply), nil }, os.Environ(), func() time.Time { return readAt })
	if err != nil || view.State != "reported" || len(accounts.ClaudeWindows(view.Details)) != 4 {
		t.Fatal("saved reading unavailable", err)
	}
	if studioWindowLabel(accountuse.WindowUse{Bucket: windows[2].Key}) != "Fable week" {
		t.Fatal("model label lost")
	}
	v := accounts.QuotaView{State: "reported", Source: accounts.ClaudeQuotaSource, RetrievedAt: &readAt, Freshness: "provider_unknown", Details: d}
	summary := accounts.SummarizeQuota(v, readAt)
	v.Summary = &summary
	text, _ := usageQuota(map[string]accounts.QuotaView{"example": v}, "example", readAt)
	if summary.Partial || summary.Rows[2].Name != "Fable week" || !strings.Contains(text, "Fable week") || dockWindowName(windows[2].Key) != "Fable week" {
		t.Fatal(summary, text)
	}
	if scope, label := limitsWindowLabel("claude-code", decide.LimitWindow{Key: windows[2].Key}); scope != "model" || label != "Fable week" {
		t.Fatal(scope, label)
	}
	u, ok := quotaViewToProbeUsage("claude-code", v, readAt)
	if !ok || len(u.Windows) != 4 || u.Windows[2].Key != windows[2].Key {
		t.Fatal(u)
	}
	v.Details = &accounts.QuotaDetails{Buckets: []accounts.QuotaBucket{d.Buckets[0], d.Buckets[2]}}
	meta := buildRoutePlanAccountMap(&accounts.File{Entries: []accounts.Entry{entry}}, accounts.View{}, map[string]accounts.QuotaView{entry.ID: v}, nil, readAt)[entry.ID]
	for _, model := range []string{"claude-fable-1", "claude-other"} {
		rung := routeplan.RungInput{Model: model}
		applyAccountMetaToRung(&rung, meta, true)
		if rung.Limit.Active != (model == "claude-fable-1") {
			t.Errorf("wrong limit on %s", model)
		}
	}
	duplicate := strings.ReplaceAll(reply, "Fable", "Opus")
	duplicate = strings.Replace(duplicate, `"seven_day_opus":null`, `"seven_day_opus":{"utilization":100,"resets_at":"2030-01-08T22:00:00Z"}`, 1)
	if got, reason := accountClaudeQuotaParse([]byte(duplicate), nil); reason != "" || got == nil || got.Partial || len(got.Buckets) != 4 {
		t.Fatal("duplicate week", reason)
	}
	for _, tc := range [][2]string{{"weekly_all", "future_kind"}, {`"surface":null`, `"surface":"example"`}, {`"percent":60`, `"percent":61`}, {`"utilization":60`, `"utilization":null`}, {" Fable ", `Fa\nble`}, {"2030-01-08T22:00:00Z", "2030-01-09T22:00:00Z"}} {
		changed := strings.Replace(reply, tc[0], tc[1], 1)
		if got, reason := accountClaudeQuotaParse([]byte(changed), nil); reason != "" || got == nil || !got.Partial {
			t.Errorf("missing partial for %q", tc)
		}
	}
}

func TestClaudeModelWeekAccountRoom(t *testing.T) {
	now := time.Date(2030, 1, 7, 12, 0, 0, 0, time.UTC)
	catalog := accounts.File{Salt: strings.Repeat("ab", 32)}
	cache := accountuse.QuotaCache{Views: map[string]accounts.QuotaView{}}
	var loops []accountuse.LoopObservation
	for i, used := range []int{60, 96} {
		id := strings.Repeat(fmt.Sprint(i+1), 32)
		catalog.Entries = append(catalog.Entries, accounts.Entry{ID: id, Label: fmt.Sprintf("Example %d", i), Provider: "claude-code"})
		raw := fmt.Sprintf(`{"rate_limits_available":true,"rate_limits":{"seven_day":{"utilization":%d},"limits":[{"kind":"weekly_scoped","group":"weekly","percent":100,"scope":{"model":{"display_name":"Fable"}}}]}}`, used)
		d, reason := accountClaudeQuotaParse([]byte(raw), nil)
		if reason != "" || d.Partial {
			t.Fatal("incomplete reading", reason)
		}
		cache.Views[id] = accounts.QuotaView{State: "reported", Source: accounts.ClaudeQuotaSource, RetrievedAt: &now, Freshness: "provider_unknown", Details: d}
		for _, name := range []string{"garden", "workshop"} {
			loops = append(loops, accountuse.LoopObservation{Loop: fmt.Sprintf("%s-%d", name, i), ActiveProvider: "claude-code", StatedAccountID: id, StatedRouteValid: true})
		}
	}
	uses := accountuse.Summarize(catalog, cache, loops, now)
	if len(uses) != 2 || len(uses[0].Loops) != 2 || len(uses[0].Windows) != 2 {
		t.Fatal(uses)
	}
	var report bytes.Buffer
	writeAccountUseText(&report, accountUseReport{Catalog: "available", ReadAt: now, Accounts: uses})
	if !strings.Contains(report.String(), "Fable week: 0% left") || strings.Contains(report.String(), accounts.ClaudeModelKey("Fable")) {
		t.Fatal(report.String())
	}
	t.Run("Studio", func(t *testing.T) {
		updating := map[string]dockAccountUpdating{uses[0].Handle: {updating: &accounts.UsageUpdating{State: "enabled"}}}
		rows := studioAccountsOf(uses, nil, false, nil, nil, updating, dockClaudeLauncher{}, now, nil, nil)
		acct := rows.Items[0]
		if len(acct.Windows) != 2 || acct.Windows[0].Name != "Fable week" || acct.Windows[0].Kind != "other" || studioAccountRoom(acct, now) != studioRoomModel {
			t.Errorf("room %v, windows %+v", studioAccountRoom(acct, now), acct.Windows)
		}
		raw, err := json.Marshal(studioSnapshot{Accounts: rows})
		if err != nil {
			t.Fatal(err)
		}
		if room := studioWeeklyRoom(raw)[acct.ID]; room == nil || *room != 40 {
			t.Fatal("wrong shared weekly room", room)
		}
	})
	t.Run("shared warning", func(t *testing.T) {
		if w := uses[0].Warning; w != nil {
			t.Errorf("model week triggered shared warning: %s", w.Text)
		}
		if w := uses[1].Warning; w == nil || w.Window != "weekly window" || len(w.Alternatives) != 1 || w.Alternatives[0].Handle != uses[0].Handle || w.Alternatives[0].RemainingPercent != 40 {
			t.Errorf("wrong shared warning or alternative: %+v", w)
		}
	})
}
