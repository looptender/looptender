package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/testexec"
)

const deviceClaudeEnv = "LOOPTENDER_DEVICE_CLAUDE"

const keychainDenied = `(deny mach-lookup (global-name "com.apple.SecurityServer") (global-name "com.apple.securityd") (global-name "com.apple.securityd.xpc") (global-name "com.apple.secd"))`

const deviceKeychainQuery = `ObjC.import("Security");
const query = $.NSMutableDictionary.dictionary;
query.setObjectForKey($("genp"), $("class"));
query.setObjectForKey($("looptender-example-missing"), $("svce"));
query.setObjectForKey($(DATA_PROTECTION), $("nleg"));
String($.SecItemCopyMatching(query, null));`

const deviceKey = "example-anthropic-key-fictional-0001"

type deviceAnswer struct {
	status int
	header map[string]string
	body   string
	stop   string
	tool   bool
	input  int
	output int

	limitAfter int
}

type deviceRequest struct {
	path, model, key string
}

type deviceEndpoint struct {
	*httptest.Server
	mu       sync.Mutex
	answer   deviceAnswer
	requests []deviceRequest
}

func newDeviceEndpoint(t *testing.T) *deviceEndpoint {
	e := &deviceEndpoint{}
	e.Server = httptest.NewServer(http.HandlerFunc(e.serve))
	t.Cleanup(e.Close)
	return e
}

func (e *deviceEndpoint) set(a deviceAnswer) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.answer, e.requests = a, nil
}

func (e *deviceEndpoint) seen() []deviceRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]deviceRequest(nil), e.requests...)
}

func (e *deviceEndpoint) serve(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	json.NewDecoder(r.Body).Decode(&in)
	key := r.Header.Get("X-Api-Key")
	if key == "" {
		key = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	e.mu.Lock()
	e.requests = append(e.requests, deviceRequest{r.URL.Path, in.Model, key})
	a, n := e.answer, len(e.requests)
	if a.limitAfter > 0 && n > a.limitAfter {
		a = deviceError(429, "rate_limit_error")
	}
	e.mu.Unlock()
	if r.URL.Path != "/v1/messages" {
		http.NotFound(w, r)
		return
	}
	for k, v := range a.header {
		w.Header().Set(k, v)
	}
	if a.status != 0 && a.status != http.StatusOK {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(a.status)
		fmt.Fprint(w, a.body)
		return
	}
	block, delta := `{"type":"text","text":""}`, `{"type":"text_delta","text":"example answer"}`
	if a.tool {
		block = fmt.Sprintf(`{"type":"tool_use","id":"toolu_example%d","name":"Read","input":{}}`, n)
		delta = `{"type":"input_json_delta","partial_json":"{\"file_path\":\"/fictional/example.txt\"}"}`
	}
	if !in.Stream {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"msg_example%d","type":"message","role":"assistant","model":%q,"content":[{"type":"text","text":"example answer"}],"stop_reason":%q,"stop_sequence":null,"usage":{"input_tokens":%d,"output_tokens":%d}}`, n, in.Model, a.stop, a.input, a.output)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, ev := range []struct{ name, data string }{
		{"message_start", fmt.Sprintf(`{"type":"message_start","message":{"id":"msg_example%d","type":"message","role":"assistant","model":%q,"content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":%d,"output_tokens":%d}}}`, n, in.Model, a.input, min(a.output, 1))},
		{"content_block_start", `{"type":"content_block_start","index":0,"content_block":` + block + `}`},
		{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":` + delta + `}`},
		{"content_block_stop", `{"type":"content_block_stop","index":0}`},
		{"message_delta", fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":%q,"stop_sequence":null},"usage":{"output_tokens":%d}}`, a.stop, a.output)},
		{"message_stop", `{"type":"message_stop"}`},
	} {
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.name, ev.data)
	}
}

type deviceClaude struct {
	cli, work, account, state, debug, profile string
}

func newDeviceClaude(t *testing.T, e *deviceEndpoint, settings string) deviceClaude {
	t.Helper()
	real, err := filepath.EvalSymlinks(os.Getenv(deviceClaudeEnv))
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(e.URL)
	if err != nil {
		t.Fatal(err)
	}
	d := deviceClaude{cli: filepath.Join(root, "claude"), work: filepath.Join(root, "work"), account: filepath.Join(root, "account"), state: filepath.Join(root, "state"), debug: filepath.Join(root, "debug.txt"), profile: filepath.Join(root, "loopback.sb")}
	home := filepath.Join(root, "home")
	for _, dir := range []string{d.work, d.account, d.state, home} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	profile := fmt.Sprintf(`(version 1)
(allow default)
(deny network*)
(allow network-outbound (remote ip "localhost:%s"))
(deny file-read-data file-write* (subpath %q))
(allow file-read-data (literal %q))
(deny process-exec (literal "/usr/bin/security"))
%s
`, u.Port(), me.HomeDir, real, keychainDenied)
	if err := os.WriteFile(d.profile, []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.account, "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	testexec.Script(t, d.cli, fmt.Sprintf(`#!/bin/sh
exec /usr/bin/env -i HOME='%s' TMPDIR='%s' PATH=/usr/bin:/bin USER=example CLAUDE_CONFIG_DIR="$CLAUDE_CONFIG_DIR" /usr/bin/sandbox-exec -f '%s' '%s' "$@" --debug-file '%s'
`, home, home, d.profile, real, d.debug))
	return d
}

func (d deviceClaude) turn(t *testing.T, model string, budget float64) *Headless {
	t.Helper()
	h := NewClaude(config.Claude{CLI: d.cli, Workdir: d.work, Model: model, Env: map[string]string{"CLAUDE_CONFIG_DIR": d.account}, ExtraArgs: []string{"--strict-mcp-config", "--tools", "Read"}}, d.state)
	if budget > 0 {
		h.CapTurn(budget)
	}
	if err := h.Send(context.Background(), "example prompt", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for {
		if running, err := h.TurnRunning(); err == nil && !running {
			break
		}
		if time.Since(start) > 8*time.Minute {
			h.Stop(context.Background())
			b, _ := os.ReadFile(d.debug)
			for _, l := range strings.Split(string(b), "\n") {
				if strings.Contains(l, "attempt") {
					t.Logf("debug %.200s", l)
				}
			}
			t.Fatal("the turn did not finish")
		}
		time.Sleep(50 * time.Millisecond)
	}
	return h
}

func deviceError(status int, kind string) deviceAnswer {
	return deviceAnswer{status: status, header: map[string]string{"x-should-retry": "false"}, body: `{"type":"error","error":{"type":"` + kind + `","message":"example message"}}`}
}

func deviceSetup(t *testing.T) (*deviceEndpoint, deviceClaude) {
	t.Helper()
	if os.Getenv(deviceClaudeEnv) == "" {
		t.Skip("set " + deviceClaudeEnv + " to the path of a real claude to run this check")
	}
	e := newDeviceEndpoint(t)
	return e, newDeviceClaude(t, e, fmt.Sprintf(`{"apiKeyHelper":"echo %s","env":{"ANTHROPIC_BASE_URL":%q}}`, deviceKey, e.URL))
}

func deviceTurnCost(t *testing.T, h *Headless) float64 {
	t.Helper()
	s, ok := h.LatestTurnSpend()
	if !ok || s.CostUSD == nil {
		t.Fatalf("no cost: %+v %v", s, ok)
	}
	return math.Round(*s.CostUSD*1e6) / 1e6
}

func deviceMarks(h *Headless) string {
	s, _ := h.LatestTurnSpend()
	return s.Basis + " " + s.Counted
}

func deviceVersion(t *testing.T, d deviceClaude) string {
	t.Helper()
	cmd := exec.Command(d.cli, "--version")
	cmd.Dir, cmd.Env = d.work, []string{"CLAUDE_CONFIG_DIR=" + d.account}
	out, err := cmd.Output()
	m := cliVersion.FindStringSubmatch(string(out))
	if err != nil || m == nil {
		t.Fatalf("the version could not be read: %v %q", err, out)
	}
	return m[1]
}

func deviceCountsAs(t *testing.T, version string, listed bool) {
	t.Helper()
	before := claudeSpec.SessionTotalVersions
	t.Cleanup(func() { claudeSpec.SessionTotalVersions = before })
	during := slices.DeleteFunc(slices.Clone(before), func(v string) bool { return v == version })
	if listed {
		during = append(during, version)
	}
	claudeSpec.SessionTotalVersions = during
}

func TestDeviceSandboxRefusesEverythingButTheEndpoint(t *testing.T) {
	e, d := deviceSetup(t)
	connect := func(addr string) string {
		out, _ := exec.Command("/usr/bin/sandbox-exec", "-f", d.profile, "/usr/bin/perl", "-MIO::Socket::INET", "-e", `print IO::Socket::INET->new(PeerAddr=>$ARGV[0],Timeout=>2)?"connected":"$!"`, addr).CombinedOutput()
		return string(out)
	}
	if got := connect(strings.TrimPrefix(e.URL, "http://")); got != "connected" {
		t.Fatalf("the endpoint: %s", got)
	}
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	for _, addr := range []string{"192.0.2.1:443", strings.TrimPrefix(other.URL, "http://")} {
		if got := connect(addr); got != "Operation not permitted" {
			t.Errorf("%s: %q", addr, got)
		}
	}
	profile, err := os.ReadFile(d.profile)
	if err != nil {
		t.Fatal(err)
	}
	open := strings.Replace(string(profile), keychainDenied, "", 1)
	if open == string(profile) {
		t.Fatal("the profile has no keychain rule")
	}
	const notFound = "-25300"
	for _, dataProtection := range []string{"false", "true"} {
		ask := func(rules string) string {
			script := strings.Replace(deviceKeychainQuery, "DATA_PROTECTION", dataProtection, 1)
			out, err := exec.Command("/usr/bin/sandbox-exec", "-p", rules, "/usr/bin/osascript", "-l", "JavaScript", "-e", script).CombinedOutput()
			if err != nil {
				t.Fatalf("the keychain question did not run: %v %s", err, out)
			}
			return strings.TrimSpace(string(out))
		}
		if got := ask(open); got != notFound {
			t.Fatalf("data protection %s: without the rule the keychain answered %s", dataProtection, got)
		}
		if got := ask(string(profile)); got != "-50" && got != "-25291" {
			t.Errorf("data protection %s: with the rule the keychain answered %s", dataProtection, got)
		}
	}
}

func TestDeviceEachTurnOfAResumedSessionHasItsOwnCostAndCap(t *testing.T) {
	e, d := deviceSetup(t)
	version := deviceVersion(t, d)
	t.Logf("claude %s, recorded: %v", version, slices.Contains(claudeSpec.SessionTotalVersions, version))
	deviceCountsAs(t, version, true)
	e.set(deviceAnswer{stop: "end_turn", input: 100000, output: 1000})
	session := ""
	for i := 1; i <= 3; i++ {
		h := d.turn(t, "claude-sonnet-5-5", 0.30)
		st, _, err := h.status()
		if err != nil {
			t.Fatal(err)
		}
		r, ok := ParseClaudeResult(st.Stdout)
		if !ok || r.Subtype != "success" || (session != "" && r.SessionID != session) {
			t.Fatalf("turn %d: %s", i, st.Stdout)
		}
		session = r.SessionID
		if reported := math.Round(*r.cost()*1e6) / 1e6; reported != math.Round(0.21*float64(i)*1e6)/1e6 {
			t.Errorf("turn %d: claude reports %v, not the session's running total", i, reported)
		}
		want := decide.PriceListed + " " + decide.CountedDifference
		if i == 1 {
			want = decide.PriceListed + " " + decide.CountedFirstTurn
		}
		if own := deviceTurnCost(t, h); own != 0.21 || deviceMarks(h) != want {
			t.Errorf("turn %d: own cost %v, %s", i, own, deviceMarks(h))
		}
	}
	e.set(deviceAnswer{stop: "tool_use", tool: true, input: 100000, output: 1000})
	h := d.turn(t, "claude-sonnet-5-5", 0.30)
	st, _, _ := h.status()
	if r, _ := ParseClaudeResult(st.Stdout); r.Subtype != "error_max_budget_usd" || len(e.seen()) > 4 {
		t.Fatalf("the cap did not stop the turn after %d requests: %s", len(e.seen()), st.Stdout)
	}
	if own := deviceTurnCost(t, h); own != 0.42 {
		t.Errorf("a turn stopped by its cap: own cost %v", own)
	}
	for _, r := range e.seen() {
		if r.path == "/v1/messages" && r.key != deviceKey {
			t.Error("a request did not carry the helper's key")
		}
	}
	if err := filepath.WalkDir(d.state, func(p string, f os.DirEntry, err error) error {
		if err != nil || f.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if strings.Contains(string(b), deviceKey) {
			t.Errorf("the key is in %s", filepath.Base(p))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceAModelWithoutAKnownPriceStillReportsAnAmount(t *testing.T) {
	e, d := deviceSetup(t)
	version := deviceVersion(t, d)
	deviceCountsAs(t, version, true)
	local := newDeviceClaude(t, e, fmt.Sprintf(`{"env":{"ANTHROPIC_BASE_URL":%q,"ANTHROPIC_AUTH_TOKEN":"example-local"}}`, e.URL))
	e.set(deviceAnswer{stop: "end_turn", input: 100000, output: 1000})
	for name, c := range map[string]deviceClaude{"a gateway": d, "a local endpoint": local} {
		h := c.turn(t, "example-gateway/example-model", 0)
		st, _, _ := h.status()
		if !strings.Contains(string(st.Stdout), `"costBasis":"unknown"`) || deviceTurnCost(t, h) <= 0 || deviceMarks(h) != decide.PriceGuessed+" "+decide.CountedFirstTurn {
			t.Errorf("%s: %s", name, st.Stdout)
		}
	}
	e.set(deviceAnswer{stop: "end_turn"})
	free := newDeviceClaude(t, e, fmt.Sprintf(`{"env":{"ANTHROPIC_BASE_URL":%q,"ANTHROPIC_AUTH_TOKEN":"example-local"}}`, e.URL))
	unmeasured := free.turn(t, "example-gateway/example-model", 0)
	if s, ok := unmeasured.LatestTurnSpend(); !ok || s.NoUsage != decide.NoUsage || s.CostUSD != nil {
		st, _, _ := unmeasured.status()
		t.Errorf("an endpoint that reports no tokens: %+v %s", s, st.Stdout)
	}
	for _, model := range []string{"example-gateway/example-model", "claude-sonnet-5-5"} {
		c := newDeviceClaude(t, e, fmt.Sprintf(`{"env":{"ANTHROPIC_BASE_URL":%q,"ANTHROPIC_AUTH_TOKEN":"example-local"}}`, e.URL))
		e.set(deviceAnswer{stop: "tool_use", tool: true, limitAfter: 3})
		h := c.turn(t, model, 0)
		st, _, _ := h.status()
		if s, ok := h.LatestTurnSpend(); !ok || s.NoUsage != decide.NoUsageAfterError || s.CostUSD != nil || !strings.Contains(string(st.Stdout), `"api_error_status":429`) {
			t.Errorf("%s, a 429 after requests without tokens: %+v %s", model, s, st.Stdout)
		}
	}
	e.set(deviceAnswer{stop: "end_turn", input: 100000, output: 1000})
	h := d.turn(t, "claude-sonnet-5-5", 0.30)
	st, _, _ := h.status()
	if earlier, ok := claudeSpec.Read(st).Models["example-gateway/example-model"]; !ok || earlier.Basis != "" || earlier.USD <= 0 {
		t.Errorf("after a model switch: %s", st.Stdout)
	}
	if own := deviceTurnCost(t, h); own != 0.21 || deviceMarks(h) != decide.PriceListed+" "+decide.CountedDifference {
		t.Errorf("after a model switch: own cost %v, %s", own, deviceMarks(h))
	}
	deviceCountsAs(t, version, false)
	h = d.turn(t, "claude-sonnet-5-5", 0.30)
	if own := deviceTurnCost(t, h); own != 0.84 || deviceMarks(h) != decide.PriceGuessed+" "+decide.CountedVersionNotChecked {
		t.Errorf("a version not on the list: own cost %v, %s", own, deviceMarks(h))
	}
}

func TestDeviceWhatClaudeReportsForEachFailure(t *testing.T) {
	for _, c := range []struct {
		name   string
		answer deviceAnswer
		status int
		class  decide.ErrorClass
	}{
		{"402", deviceError(402, "billing_error"), 402, decide.ErrUnknown},
		{"401", deviceError(401, "authentication_error"), 401, decide.ErrAuth},
		{"403", deviceError(403, "permission_error"), 403, decide.ErrRestricted},
		{"429", deviceError(429, "rate_limit_error"), 429, decide.ErrRateLimit},
		{"529", deviceError(529, "overloaded_error"), 529, decide.ErrOverloaded},
		{"refusal", deviceAnswer{stop: "refusal", input: 100000, output: 10}, 0, decide.ErrRefused},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e, d := deviceSetup(t)
			e.set(c.answer)
			start := time.Now()
			h := d.turn(t, "claude-sonnet-5-5", 0)
			obs, err := h.Observe(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			status := 0
			if obs.Evidence.HTTPStatus != nil {
				status = *obs.Evidence.HTTPStatus
			}
			if obs.State != decide.Error || obs.ErrorClass != c.class || status != c.status {
				t.Errorf("state %s class %s status %d", obs.State, obs.ErrorClass, status)
			}
			t.Logf("%d requests in %v, cost %v", len(e.seen()), time.Since(start).Round(time.Second), deviceTurnCost(t, h))
		})
	}
}
