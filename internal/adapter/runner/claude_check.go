package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

const (
	CaseResumedSession = "resumed_session"
	CaseCap            = "cap"
	CaseUnpricedModel  = "unpriced_model"
)

const deviceKey = "example-anthropic-key-fictional-0001"

const (
	deviceTurnLimit  = 8 * time.Minute
	deviceStopLimit  = 30 * time.Second
	deviceModel      = "claude-sonnet-5-5"
	deviceOtherModel = "example-gateway/example-model"
)

var ErrClaudeCheckNeedsMacOS = errors.New("this check runs only on macOS for now, because it depends on the macOS sandbox")

type ClaudeCheck struct {
	Version    string
	SHA256     string
	FailedCase string
	Why        string

	program string
}

type caseFailure struct{ name, why string }

func (f *caseFailure) Error() string { return f.name + ": " + f.why }

func ClaudeCheckAvailable() error {
	if runtime.GOOS != "darwin" {
		return ErrClaudeCheckNeedsMacOS
	}
	return nil
}

func CheckClaude(ctx context.Context, program string, say func(string)) (ClaudeCheck, error) {
	if err := ClaudeCheckAvailable(); err != nil {
		return ClaudeCheck{}, err
	}
	var out ClaudeCheck
	err := inDeviceScratch(func(root string) error {
		b, err := newDeviceBench(ctx, program, root)
		if err != nil {
			return err
		}
		defer b.close()
		out.program = b.program
		if out.SHA256, err = fileSHA256(b.program); err != nil {
			return errors.New("the program could not be read")
		}
		d, err := b.claude(b.helperSettings())
		if err != nil {
			return err
		}
		say("the sandbox refuses every connection but the one to the fake endpoint")
		if err := b.sandboxRefuses(ctx, d.profile); err != nil {
			return err
		}
		if out.Version, err = d.version(ctx); err != nil {
			return err
		}
		say("three turns in one resumed session, and the cap on a turn")
		if err := b.resumedSession(ctx, d); err != nil {
			return err
		}
		if err := b.capStopsATurn(ctx, d); err != nil {
			return err
		}
		say("a model without a known price")
		gateway, err := b.claude(b.helperSettings())
		if err != nil {
			return err
		}
		return b.unpricedModel(ctx, gateway)
	})
	if stopped := ctx.Err(); stopped != nil {
		return ClaudeCheck{}, errors.Join(errors.New("the check was stopped"), leftBehind(err))
	}
	var failed *caseFailure
	if errors.As(err, &failed) {
		out.FailedCase, out.Why, err = failed.name, failed.why, nil
	}
	if err != nil {
		return ClaudeCheck{}, err
	}
	return out, nil
}

func (c ClaudeCheck) Unchanged(ctx context.Context) error {
	return inDeviceScratch(func(root string) error {
		b, err := newDeviceBench(ctx, c.program, root)
		if err != nil {
			return err
		}
		defer b.close()
		d, err := b.claude(b.helperSettings())
		if err != nil {
			return err
		}
		if err := b.sandboxRefuses(ctx, d.profile); err != nil {
			return err
		}
		sum, err := fileSHA256(b.program)
		if err != nil || b.program != c.program || sum != c.SHA256 {
			return errors.New("the program changed since the check started")
		}
		if version, err := d.version(ctx); err != nil || version != c.Version {
			return errors.New("the program's version changed since the check started")
		}
		if after, err := fileSHA256(b.program); err != nil || after != c.SHA256 {
			return errors.New("the program changed since the check started")
		}
		return nil
	})
}

type scratchLeft struct{ path string }

func (s *scratchLeft) Error() string {
	return "the scratch folder " + s.path + " could not be deleted; delete it yourself"
}

func leftBehind(err error) error {
	var left *scratchLeft
	if errors.As(err, &left) {
		return left
	}
	return nil
}

func inDeviceScratch(work func(root string) error) (err error) {
	made, err := os.MkdirTemp("", "looptender-claude-check-")
	if err != nil {
		return errors.New("a scratch folder could not be made")
	}
	defer func() {
		var left error
		for range 20 {
			if left = os.RemoveAll(made); left == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		err = &scratchLeft{made}
	}()
	root, err := filepath.EvalSymlinks(made)
	if err != nil {
		return errors.New("a scratch folder could not be made")
	}
	return work(root)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

var machOStarts = []string{"\xcf\xfa\xed\xfe", "\xca\xfe\xba\xbe", "\xca\xfe\xba\xbf"}

func deviceProgram(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", errors.New("the program could not be found")
	}
	if path, err = filepath.EvalSymlinks(path); err != nil {
		return "", errors.New("the program could not be found")
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return "", errors.New("the program is not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", errors.New("the program could not be read")
	}
	defer f.Close()
	start := make([]byte, 4)
	if _, err := io.ReadFull(f, start); err != nil || !slices.Contains(machOStarts, string(start)) {
		return "", errors.New("the program is a script or a launcher, so its hash would not identify what it runs")
	}
	return path, nil
}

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
	URL string

	server   *http.Server
	mu       sync.Mutex
	answer   deviceAnswer
	requests []deviceRequest
	served   int
	refused  int
}

func newDeviceEndpoint() (*deviceEndpoint, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, errors.New("the fake endpoint could not be started")
	}
	e := &deviceEndpoint{URL: "http://" + l.Addr().String()}
	e.server = &http.Server{Handler: http.HandlerFunc(e.serve), ReadHeaderTimeout: 30 * time.Second}
	go e.server.Serve(l)
	return e, nil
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

func (e *deviceEndpoint) counts() (served, refused int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.served, e.refused
}

func (e *deviceEndpoint) serve(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	json.NewDecoder(io.LimitReader(r.Body, 64<<20)).Decode(&in)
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
	if r.URL.Path == "/v1/messages" {
		e.served++
		if a.status != 0 && a.status != http.StatusOK {
			e.refused++
		}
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
	streamDeviceAnswer(w, a, n, in.Model, block, delta)
}

func streamDeviceAnswer(w http.ResponseWriter, a deviceAnswer, n int, model, block, delta string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, ev := range []struct{ name, data string }{
		{"message_start", fmt.Sprintf(`{"type":"message_start","message":{"id":"msg_example%d","type":"message","role":"assistant","model":%q,"content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":%d,"output_tokens":%d}}}`, n, model, a.input, min(a.output, 1))},
		{"content_block_start", `{"type":"content_block_start","index":0,"content_block":` + block + `}`},
		{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":` + delta + `}`},
		{"content_block_stop", `{"type":"content_block_stop","index":0}`},
		{"message_delta", fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":%q,"stop_sequence":null},"usage":{"output_tokens":%d}}`, a.stop, a.output)},
		{"message_stop", `{"type":"message_stop"}`},
	} {
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.name, ev.data)
	}
}

func deviceError(status int, kind string) deviceAnswer {
	return deviceAnswer{status: status, header: map[string]string{"x-should-retry": "false"}, body: `{"type":"error","error":{"type":"` + kind + `","message":"example message"}}`}
}

type deviceBench struct {
	*deviceEndpoint
	program, root, home string
}

func newDeviceBench(ctx context.Context, program, root string) (*deviceBench, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	real, err := deviceProgram(program)
	if err != nil {
		return nil, err
	}
	me, err := user.Current()
	if err != nil || me.HomeDir == "" {
		return nil, errors.New("your home folder could not be found")
	}
	home, err := filepath.EvalSymlinks(me.HomeDir)
	if err != nil {
		return nil, errors.New("your home folder could not be found")
	}
	e, err := newDeviceEndpoint()
	if err != nil {
		return nil, err
	}
	return &deviceBench{deviceEndpoint: e, program: real, root: root, home: home}, nil
}

func (b *deviceBench) close() { b.server.Close() }

func (b *deviceBench) helperSettings() string {
	return fmt.Sprintf(`{"apiKeyHelper":"echo %s","env":{"ANTHROPIC_BASE_URL":%q}}`, deviceKey, b.URL)
}

func (b *deviceBench) localSettings() string {
	return fmt.Sprintf(`{"env":{"ANTHROPIC_BASE_URL":%q,"ANTHROPIC_AUTH_TOKEN":"example-local"}}`, b.URL)
}

type deviceClaude struct {
	cli, work, account, state, debug, profile string
}

func (b *deviceBench) claude(settings string) (deviceClaude, error) {
	failed := errors.New("the check's scratch files could not be written")
	root, err := os.MkdirTemp(b.root, "claude-")
	if err != nil {
		return deviceClaude{}, failed
	}
	d := deviceClaude{cli: filepath.Join(root, "claude"), work: filepath.Join(root, "work"), account: filepath.Join(root, "account"), state: filepath.Join(root, "state"), debug: filepath.Join(root, "debug.txt"), profile: filepath.Join(root, "loopback.sb")}
	home := filepath.Join(root, "home")
	for _, dir := range []string{d.work, d.account, d.state, home} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			return deviceClaude{}, failed
		}
	}
	script := fmt.Sprintf(`#!/bin/sh
exec /usr/bin/env -i HOME=%s TMPDIR=%s PATH=/usr/bin:/bin USER=example CLAUDE_CONFIG_DIR="$CLAUDE_CONFIG_DIR" /usr/bin/sandbox-exec -f %s %s "$@" --debug-file %s
`, shellQuoted(home), shellQuoted(home), shellQuoted(d.profile), shellQuoted(b.program), shellQuoted(d.debug))
	for _, f := range []struct {
		path, text string
		mode       os.FileMode
	}{{d.profile, b.profile(), 0o600}, {filepath.Join(d.account, "settings.json"), settings, 0o600}, {d.cli, script, 0o700}} {
		if err := os.WriteFile(f.path, []byte(f.text), f.mode); err != nil {
			return deviceClaude{}, failed
		}
	}
	return d, nil
}

const keychainDenied = `(deny mach-lookup (global-name "com.apple.SecurityServer") (global-name "com.apple.securityd") (global-name "com.apple.securityd.xpc") (global-name "com.apple.secd"))`

func (b *deviceBench) profile() string {
	return fmt.Sprintf(`(version 1)
(allow default)
(deny network*)
(allow network-outbound (remote ip "localhost:%s"))
(deny file-read-data file-write* (subpath %q))
(allow file-read-data (literal %q))
(allow file-read-data file-write* (subpath %q))
(deny process-exec (literal "/usr/bin/security") (literal "/usr/bin/open") (literal "/usr/bin/osascript") (literal "/bin/launchctl"))
(deny appleevent-send)
(deny mach-lookup (global-name "com.apple.nsurlsessiond"))
`+keychainDenied+`
`, b.port(), b.home, b.program, b.root)
}

func (b *deviceBench) port() string { return b.URL[strings.LastIndex(b.URL, ":")+1:] }

func shellQuoted(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

const sandboxRefusal = "Operation not permitted"

func deviceConnect(ctx context.Context, profile, addr string) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", "-f", profile, "/usr/bin/perl", "-MIO::Socket::INET", "-e", `print IO::Socket::INET->new(PeerAddr=>$ARGV[0],Timeout=>2)?"connected":"$!"`, addr)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	out, _ := cmd.CombinedOutput()
	return string(out)
}

func (b *deviceBench) sandboxRefuses(ctx context.Context, profile string) error {
	other, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.New("the sandbox could not be tested")
	}
	defer other.Close()
	for _, addr := range []string{other.Addr().String(), "192.0.2.1:443"} {
		if deviceConnect(ctx, profile, addr) != sandboxRefusal {
			return errors.New("the sandbox did not refuse a connection it must refuse, so Claude Code was not started")
		}
	}
	if deviceConnect(ctx, profile, strings.TrimPrefix(b.URL, "http://")) != "connected" {
		return errors.New("the sandbox did not let the fake endpoint be reached, so Claude Code was not started")
	}
	return nil
}

func (d deviceClaude) version(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, d.cli, "--version")
	cmd.Dir, cmd.Env, cmd.WaitDelay = d.work, []string{"CLAUDE_CONFIG_DIR=" + d.account}, time.Second
	out := &boundedBuffer{limit: 128}
	cmd.Stdout = out
	err := cmd.Run()
	m := cliVersion.FindStringSubmatch(out.buf.String())
	if err != nil || out.over || m == nil {
		return "", errors.New("the program did not say which Claude Code version it is")
	}
	return m[1], nil
}

type deviceTurn struct {
	*Headless
	status Status
	result ClaudeResult
}

func (d deviceClaude) headless(model string) *Headless {
	return NewClaude(config.Claude{CLI: d.cli, Workdir: d.work, Model: model, Env: map[string]string{"CLAUDE_CONFIG_DIR": d.account}, ExtraArgs: []string{"--strict-mcp-config", "--tools", "Read"}}, d.state)
}

func (d deviceClaude) send(ctx context.Context, model string, budget float64) (*Headless, error) {
	h := d.headless(model)
	h.underCheck = true
	return h, runDeviceTurn(ctx, h, budget)
}

func runDeviceTurn(ctx context.Context, h *Headless, budget float64) error {
	if budget > 0 {
		h.CapTurn(budget)
	}
	if err := h.Send(ctx, "example prompt", adapter.ModeAuto); err != nil {
		return errors.New("a turn could not be started")
	}
	ended := func() bool {
		running, err := h.TurnRunning()
		return err == nil && !running
	}
	limit := time.Now().Add(deviceTurnLimit)
	for !ended() {
		if ctx.Err() == nil && time.Now().Before(limit) {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		h.Stop(context.Background())
		for until := time.Now().Add(deviceStopLimit); !ended(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(until) {
				return errors.New("a turn did not finish and could not be stopped")
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return errors.New("a turn did not finish in time")
	}
	return nil
}

func (b *deviceBench) turn(ctx context.Context, d deviceClaude, model string, budget float64) (deviceTurn, error) {
	served, refused := b.counts()
	h, err := d.send(ctx, model, budget)
	if err != nil {
		return deviceTurn{}, err
	}
	st, _, err := h.status()
	if err != nil {
		return deviceTurn{}, errors.New("a turn could not be read")
	}
	r, ok := ParseClaudeResult(st.Stdout)
	if !ok {
		return deviceTurn{}, errors.New("a turn ended without a result")
	}
	servedNow, refusedNow := b.counts()
	if servedNow == served {
		return deviceTurn{}, errors.New("a turn ended without asking the fake endpoint anything")
	}
	if (r.IsError || r.Subtype != "success") && r.Subtype != "error_max_budget_usd" && refusedNow == refused {
		return deviceTurn{}, errors.New("a turn ended in an error the fake endpoint did not send, which the sandbox may have caused")
	}
	return deviceTurn{h, st, r}, nil
}

func (t deviceTurn) ownCost() (float64, bool) {
	s, ok := t.LatestTurnSpend()
	if !ok || s.CostUSD == nil {
		return 0, false
	}
	return roundedUSD(*s.CostUSD), true
}

func roundedUSD(v float64) float64 { return math.Round(v*1e6) / 1e6 }

func (t deviceTurn) costs(want float64, basis string, counted ...string) string {
	own, ok := t.ownCost()
	s, _ := t.LatestTurnSpend()
	switch {
	case !ok:
		return "no cost was reported"
	case own != want:
		return fmt.Sprintf("the turn's own cost reads %v, not %v", own, want)
	case s.Basis != basis || !slices.Contains(counted, s.Counted):
		return fmt.Sprintf("the cost was taken as %s, %s", s.Basis, s.Counted)
	}
	return ""
}

var countedAsDifference = []string{decide.CountedDifference, decide.CountedDifferenceOnDevice}

func (b *deviceBench) resumedSession(ctx context.Context, d deviceClaude) error {
	fail := func(turn int, why string) error {
		return &caseFailure{CaseResumedSession, fmt.Sprintf("turn %d: %s", turn, why)}
	}
	b.set(deviceAnswer{stop: "end_turn", input: 100000, output: 1000})
	session := ""
	for i := 1; i <= 3; i++ {
		t, err := b.turn(ctx, d, deviceModel, 0.30)
		if err != nil {
			return err
		}
		if t.result.Subtype != "success" || t.result.SessionID == "" || (session != "" && t.result.SessionID != session) {
			return fail(i, "it did not succeed in the same session")
		}
		session = t.result.SessionID
		reported := t.result.cost()
		if reported == nil {
			return fail(i, "no cost was reported")
		}
		if want := roundedUSD(0.21 * float64(i)); roundedUSD(*reported) != want {
			return fail(i, fmt.Sprintf("Claude Code reports %v, not the session's running total %v", roundedUSD(*reported), want))
		}
		counted := countedAsDifference
		if i == 1 {
			counted = []string{decide.CountedFirstTurn}
		}
		if why := t.costs(0.21, decide.PriceListed, counted...); why != "" {
			return fail(i, why)
		}
	}
	return b.onlyTheFictionalKey()
}

func (b *deviceBench) onlyTheFictionalKey() error {
	for _, r := range b.seen() {
		if r.path == "/v1/messages" && r.key != deviceKey {
			return errors.New("a request did not carry the fictional key")
		}
	}
	return nil
}

func (b *deviceBench) capStopsATurn(ctx context.Context, d deviceClaude) error {
	b.set(deviceAnswer{stop: "tool_use", tool: true, input: 100000, output: 1000})
	t, err := b.turn(ctx, d, deviceModel, 0.30)
	if err != nil {
		return err
	}
	if n := len(b.seen()); t.result.Subtype != "error_max_budget_usd" || n > 4 {
		return &caseFailure{CaseCap, fmt.Sprintf("the cap did not stop the turn after %d requests", n)}
	}
	if why := t.costs(0.42, decide.PriceListed, countedAsDifference...); why != "" {
		return &caseFailure{CaseCap, why}
	}
	return b.onlyTheFictionalKey()
}

func (b *deviceBench) unpricedModel(ctx context.Context, gateway deviceClaude) error {
	fail := func(when, why string) error { return &caseFailure{CaseUnpricedModel, when + ": " + why} }
	turn := func(settings, model string) (deviceTurn, error) {
		d, err := b.claude(settings)
		if err != nil {
			return deviceTurn{}, err
		}
		return b.turn(ctx, d, model, 0)
	}
	guessed := func(when string, t deviceTurn) error {
		if !strings.Contains(string(t.status.Stdout), `"costBasis":"unknown"`) {
			return fail(when, "the price is not marked as unknown")
		}
		if own, _ := t.ownCost(); own <= 0 {
			return fail(when, "no cost was reported")
		} else if why := t.costs(own, decide.PriceGuessed, decide.CountedFirstTurn); why != "" {
			return fail(when, why)
		}
		return nil
	}
	b.set(deviceAnswer{stop: "end_turn", input: 100000, output: 1000})
	t, err := b.turn(ctx, gateway, deviceOtherModel, 0)
	if err != nil {
		return err
	}
	if err := guessed("a gateway", t); err != nil {
		return err
	}
	if t, err = turn(b.localSettings(), deviceOtherModel); err != nil {
		return err
	}
	if err := guessed("a local endpoint", t); err != nil {
		return err
	}
	b.set(deviceAnswer{stop: "end_turn"})
	if t, err = turn(b.localSettings(), deviceOtherModel); err != nil {
		return err
	}
	if s, ok := t.LatestTurnSpend(); !ok || s.NoUsage != decide.NoUsage || s.CostUSD != nil {
		return fail("an endpoint that reports no tokens", "the turn's spend does not read as unknown")
	}
	for _, model := range []string{deviceOtherModel, deviceModel} {
		b.set(deviceAnswer{stop: "tool_use", tool: true, limitAfter: 3})
		if t, err = turn(b.localSettings(), model); err != nil {
			return err
		}
		if s, ok := t.LatestTurnSpend(); !ok || s.NoUsage != decide.NoUsageAfterError || s.CostUSD != nil || !strings.Contains(string(t.status.Stdout), `"api_error_status":429`) {
			return fail("a 429 after requests without tokens", "the turn's spend does not read as unknown")
		}
	}
	b.set(deviceAnswer{stop: "end_turn", input: 100000, output: 1000})
	if t, err = b.turn(ctx, gateway, deviceModel, 0.30); err != nil {
		return err
	}
	if earlier, ok := t.result.models()[deviceOtherModel]; !ok || earlier.Basis != "" || earlier.USD <= 0 {
		return fail("after a change of model", "the earlier model is not listed as expected")
	}
	if why := t.costs(0.21, decide.PriceListed, countedAsDifference...); why != "" {
		return fail("after a change of model", why)
	}
	return nil
}
