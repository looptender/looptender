package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
)

const (
	ACPProfileGrok = "grok"

	grokACPFactsName       = "acp-grok-facts.json"
	grokACPSetupFrameLimit = 1024
	grokACPAuthMethodLimit = 16
	grokACPRateLimitedCode = acpQuotaExceededCode
	grokACPAuthRequest     = "keepgoing-auth"
	grokACPQuestion        = "_x.ai/ask_user_question"
	grokACPPlanApproval    = "_x.ai/exit_plan_mode"
	acpAuthRequiredCode    = -32000
)

type GrokACPSettings struct {
	Model        string
	Authenticate bool
	Latch        func() error
	Release      func() error
}

type GrokACPOutcome struct {
	AntigravityACPOutcome
	RateLimited   bool
	QuotaReset    time.Time
	SignInNeeded  bool
	ModelMismatch bool
	Usage         turnUsageCounts
}

type GrokACPGate struct {
	inner       *AntigravityACPGate
	want        GrokACPSettings
	method      string
	several     bool
	auth        string
	setupFrames int
	rateLimited bool
	out         GrokACPOutcome
}

func NewGrokACPGate(saved string, want GrokACPSettings) (*GrokACPGate, error) {
	inner, err := NewAntigravityACPGate(saved)
	if err != nil {
		return nil, err
	}
	if want.Model != "" && !acpIdentifier(want.Model) {
		return nil, errors.New("acp: invalid model setting")
	}
	inner.questions = true
	return &GrokACPGate{inner: inner, want: want}, nil
}

func (g *GrokACPGate) Outcome() GrokACPOutcome {
	out := g.out
	out.AntigravityACPOutcome = g.inner.Outcome()
	return out
}

func (g *GrokACPGate) fail() error { return g.inner.fail() }

func (g *GrokACPGate) Authenticate() ([]byte, error) {
	if g.auth != "pending" || g.inner.phase != "initialized" {
		return nil, g.fail()
	}
	b, err := acpRequest(grokACPAuthRequest, "authenticate", map[string]string{"methodId": g.method})
	if err != nil {
		return nil, g.fail()
	}
	g.auth = "sent"
	return b, nil
}

func (g *GrokACPGate) readyToOpen() bool {
	return g.inner.phase == "initialized" && (g.auth == "" || g.auth == "done")
}

func (g *GrokACPGate) setupFrame() error {
	if g.setupFrames >= grokACPSetupFrameLimit {
		return g.fail()
	}
	g.setupFrames++
	return nil
}

func (g *GrokACPGate) Receive(frame []byte) ([][]byte, error) {
	in := g.inner
	if in.phase == "new" || in.phase == "failed" || in.phase == "done" || len(frame) > antigravityACPFrameLimit || !utf8.Valid(frame) {
		return nil, g.fail()
	}
	fields, err := cursorObject(frame)
	if err != nil || !acpStringEquals(fields, "jsonrpc", "2.0") {
		return nil, g.fail()
	}
	_, hasID := fields["id"]
	var method string
	if _, named := fields["method"]; named {
		if !acpString(fields, "method", &method) {
			return nil, g.fail()
		}
		if strings.HasPrefix(method, "_x.ai/") || strings.HasPrefix(method, "x.ai/") {
			if hasID && (method == grokACPQuestion || method == grokACPPlanApproval) {
				return g.holdForPerson(fields)
			}
			if hasID {
				return nil, g.fail()
			}
			if in.phase != "prompting" && in.phase != "cancelling" {
				return nil, g.setupFrame()
			}
			if method == "_x.ai/session_notification" && grokRetryRateLimited(fields["params"], in.out.SessionID) {
				g.rateLimited = true
			}
			return nil, nil
		}
		if method == "session/update" && in.phase == "opening" && in.saved != "" && !hasID {
			params, err := cursorObject(fields["params"])
			if err != nil || !acpStringEquals(params, "sessionId", in.saved) {
				return nil, g.fail()
			}
			return nil, g.setupFrame()
		}
		return in.Receive(frame)
	}
	var usage turnUsageCounts
	switch {
	case g.auth == "sent":
		return nil, g.receiveAuth(fields)
	case in.phase == "initializing":
		if err := g.readAuthMethods(fields); err != nil {
			return nil, err
		}
		outgoing, err := in.Receive(frame)
		if err != nil {
			return outgoing, err
		}
		return outgoing, nil
	case in.phase == "opening":
		if _, failed := fields["error"]; failed {
			return nil, g.receiveOpenError(fields)
		}
	case in.phase == "prompting":
		if _, failed := fields["error"]; failed {
			return nil, g.receivePromptError(fields)
		}
		usage = grokPromptUsage(fields["result"])
	case in.phase == "cancelling":
		usage = grokPromptUsage(fields["result"])
	}
	outgoing, err := in.Receive(frame)
	if err == nil && usage.hasAny() {
		g.out.Usage = usage
	}
	if err == nil && in.phase == "ready" && g.want.Model != "" && in.model != g.want.Model {
		g.out.ModelMismatch = true
		return nil, g.fail()
	}
	return outgoing, err
}

func (g *GrokACPGate) holdForPerson(fields map[string]json.RawMessage) ([][]byte, error) {
	in := g.inner
	if in.phase != "prompting" && in.phase != "cancelling" {
		return nil, g.fail()
	}
	key, valid := acpRequestID(fields["id"])
	params, err := cursorObject(fields["params"])
	var toolID string
	if err != nil || !valid || in.permissions[key] || len(in.permissions) >= antigravityACPPermissionLimit ||
		!acpStringEquals(params, "sessionId", in.out.SessionID) || !acpString(params, "toolCallId", &toolID) || !acpIdentifier(toolID) {
		return nil, g.fail()
	}
	in.permissions[key] = true
	return in.deferToPerson(fields["id"], map[string]string{"outcome": "cancelled"}), nil
}

func (g *GrokACPGate) readAuthMethods(fields map[string]json.RawMessage) error {
	payload, err := cursorObject(fields["result"])
	if err != nil {
		return nil
	}
	raw, ok := payload["authMethods"]
	if !ok || string(raw) == "null" {
		return nil
	}
	var methods []json.RawMessage
	if json.Unmarshal(raw, &methods) != nil || len(methods) > grokACPAuthMethodLimit {
		return g.fail()
	}
	ids := make([]string, len(methods))
	for i, method := range methods {
		m, err := cursorObject(method)
		if err != nil || !acpString(m, "id", &ids[i]) || !acpIdentifier(ids[i]) {
			return g.fail()
		}
	}
	switch len(ids) {
	case 0:
	case 1:
		g.method = ids[0]
	default:
		g.several = true
	}
	return nil
}

func (g *GrokACPGate) receiveAuth(fields map[string]json.RawMessage) error {
	_, result := fields["result"]
	_, rpcError := fields["error"]
	_, params := fields["params"]
	if !acpStringEquals(fields, "id", grokACPAuthRequest) || result == rpcError || params {
		return g.fail()
	}
	if rpcError {
		g.out.SignInNeeded = true
		return g.fail()
	}
	if _, err := cursorObject(fields["result"]); err != nil {
		return g.fail()
	}
	g.auth = "done"
	return nil
}

func (g *GrokACPGate) receiveOpenError(fields map[string]json.RawMessage) error {
	_, result := fields["result"]
	_, params := fields["params"]
	if !acpStringEquals(fields, "id", "keepgoing-open") || result || params {
		return g.fail()
	}
	body, err := cursorObject(fields["error"])
	if err != nil {
		return g.fail()
	}
	var code int
	if json.Unmarshal(body["code"], &code) != nil || code != acpAuthRequiredCode {
		return g.fail()
	}
	if g.several {
		return g.fail()
	}
	if g.auth != "" || g.method == "" || !g.want.Authenticate {
		g.out.SignInNeeded = true
		return g.fail()
	}
	g.auth = "pending"
	g.inner.phase = "initialized"
	return nil
}

func (g *GrokACPGate) receivePromptError(fields map[string]json.RawMessage) error {
	_, result := fields["result"]
	_, params := fields["params"]
	if !acpStringEquals(fields, "id", "keepgoing-prompt") || result || params {
		return g.fail()
	}
	body, err := cursorObject(fields["error"])
	if err != nil {
		return g.fail()
	}
	var code int
	if json.Unmarshal(body["code"], &code) != nil || code != grokACPRateLimitedCode || !g.inner.quota && !g.rateLimited {
		return g.fail()
	}
	g.out.RateLimited = true
	g.out.QuotaReset, _ = acpQuotaReset(body)
	g.inner.out.TurnReturned = false
	g.inner.phase = "done"
	return nil
}

func grokRetryRateLimited(raw json.RawMessage, session string) bool {
	params, err := cursorObject(raw)
	if err != nil || !acpStringEquals(params, "sessionId", session) {
		return false
	}
	update, err := cursorObject(params["update"])
	if err != nil || !acpStringEquals(update, "sessionUpdate", "retry_state") {
		return false
	}
	if _, typed := update["error_type"]; typed {
		return acpStringEquals(update, "error_type", "rate_limited")
	}
	return acpStringEquals(update, "type", "exhausted") && string(update["is_rate_limited"]) == "true"
}

func ExchangeGrokACP(ctx context.Context, r io.Reader, w io.Writer, saved, cwd, prompt string, want GrokACPSettings, checkpoint func(context.Context, AntigravityACPCheckpoint) error) (GrokACPOutcome, error) {
	g, err := NewGrokACPGate(saved, want)
	if err != nil {
		return GrokACPOutcome{AntigravityACPOutcome: AntigravityACPOutcome{Failed: true}}, errors.New("acp: exchange configuration failed")
	}
	fail := func(stage string) (GrokACPOutcome, error) {
		if g.auth == "sent" && (stage == "read" || stage == "cancelled") {
			g.out.SignInNeeded = true
		}
		_ = g.fail()
		if stage == "cancelled" {
			return g.Outcome(), errors.New("acp: exchange cancelled")
		}
		return g.Outcome(), errors.New("acp: exchange " + stage + " failed")
	}
	if ctx == nil || r == nil || w == nil || checkpoint == nil {
		return fail("configuration")
	}
	if _, err := acpOpenSessionFrame(saved, cwd, false); err != nil {
		return fail("configuration")
	}
	promptSession := saved
	if promptSession == "" {
		promptSession = strings.Repeat("<", 256)
	}
	if _, err := acpPromptFrame(promptSession, prompt); err != nil {
		return fail("configuration")
	}
	write := func(frame []byte) string {
		if ctx.Err() != nil {
			return "cancelled"
		}
		n, err := w.Write(frame)
		if err != nil || n != len(frame) {
			return "write"
		}
		return ""
	}
	save := func(record AntigravityACPCheckpoint) string {
		if ctx.Err() != nil {
			return "cancelled"
		}
		if err := checkpoint(ctx, record); err != nil {
			return "checkpoint"
		}
		if ctx.Err() != nil {
			return "cancelled"
		}
		return ""
	}
	initial, err := g.inner.Initialize()
	if err != nil {
		return fail("protocol")
	}
	if stage := write(initial); stage != "" {
		return fail(stage)
	}
	reader := bufio.NewReaderSize(r, 4096)
	for {
		if ctx.Err() != nil {
			return fail("cancelled")
		}
		frame, err := readAntigravityACPFrame(ctx, reader, antigravityACPFrameLimit)
		if err != nil {
			return fail("read")
		}
		if ctx.Err() != nil {
			return fail("cancelled")
		}
		outgoing, err := g.Receive(frame)
		if err != nil {
			return fail("protocol")
		}
		if len(outgoing) > 0 {
			if !g.inner.takeCustomReply() {
				if !g.inner.out.NeedsUser {
					return fail("protocol")
				}
				if stage := save(AntigravityACPCheckpoint{SessionID: g.inner.out.SessionID, NeedsUser: true}); stage != "" {
					return fail(stage)
				}
			}
			for _, reply := range outgoing {
				if stage := write(reply); stage != "" {
					return fail(stage)
				}
			}
		}
		switch {
		case g.auth == "pending":
			if want.Latch == nil || want.Latch() != nil {
				g.out.SignInNeeded = true
				return fail("checkpoint")
			}
			frame, err := g.Authenticate()
			if err != nil {
				return fail("protocol")
			}
			if stage := write(frame); stage != "" {
				return fail(stage)
			}
		case g.readyToOpen():
			frame, err := g.inner.OpenSession(cwd)
			if err != nil {
				return fail("configuration")
			}
			if stage := write(frame); stage != "" {
				return fail(stage)
			}
		case g.inner.phase == "ready":
			if g.auth == "done" && want.Release != nil {
				_ = want.Release()
				g.auth = "released"
			}
			frame, err := g.inner.Prompt(prompt)
			if err != nil {
				return fail("configuration")
			}
			if stage := save(AntigravityACPCheckpoint{SessionID: g.inner.out.SessionID, BeforePrompt: true}); stage != "" {
				return fail(stage)
			}
			if stage := write(frame); stage != "" {
				return fail(stage)
			}
		case g.inner.phase == "done":
			return g.Outcome(), nil
		}
	}
}

type grokFacts struct {
	turn                                              string
	rateLimited, signInNeeded, modelMismatch, refused bool
	resetsAt                                          time.Time
}

func (d Dir) saveGrokFacts(f grokFacts) error {
	b, err := json.Marshal(struct {
		Version       int    `json:"version"`
		Turn          string `json:"turn"`
		RateLimited   bool   `json:"rateLimited"`
		SignInNeeded  bool   `json:"signInNeeded"`
		ModelMismatch bool   `json:"modelMismatch"`
		Refused       bool   `json:"refused"`
		ResetsAtMs    int64  `json:"resetsAtMs"`
	}{1, f.turn, f.rateLimited, f.signInNeeded, f.modelMismatch, f.refused, resetsMs(f.resetsAt)})
	if err != nil {
		return err
	}
	_, err = d.publishAntigravityOnce(grokACPFactsName, b)
	return err
}

func (d Dir) grokFacts(turn string) (grokFacts, bool) {
	fields, err := d.readAntigravityObject(grokACPFactsName, 7)
	if err != nil || fields == nil {
		return grokFacts{}, false
	}
	var version int
	if json.Unmarshal(fields["version"], &version) != nil || version != 1 {
		return grokFacts{}, false
	}
	f := grokFacts{}
	flag := func(key string, v *bool) bool {
		switch string(fields[key]) {
		case "true":
			*v = true
		case "false":
		default:
			return false
		}
		return true
	}
	if !acpString(fields, "turn", &f.turn) || f.turn != turn ||
		!flag("rateLimited", &f.rateLimited) || !flag("signInNeeded", &f.signInNeeded) || !flag("modelMismatch", &f.modelMismatch) || !flag("refused", &f.refused) {
		return grokFacts{}, false
	}
	var resets int64
	if json.Unmarshal(fields["resetsAtMs"], &resets) != nil || resets < 0 || (resets > 0 && !f.rateLimited) {
		return grokFacts{}, false
	}
	if resets > 0 {
		f.resetsAt = time.UnixMilli(resets).UTC()
	}
	return f, true
}

func (a *Antigravity) classifyGrok(v antigravityView, failed decide.Observation) decide.Observation {
	if !v.hasTurn || (v.hasHold && v.hold.NeedsUser) {
		return failed
	}
	facts, ok := v.turnDir.grokFacts(v.turn)
	if !ok {
		return failed
	}
	exit := failed.Evidence.ExitCode
	switch {
	case facts.refused:
		failed.ErrorClass = decide.ErrRefused
		failed.Evidence = evidence.Clean(evidence.Detail{Source: "grok_acp", Code: "refusal", ExitCode: exit})
	case facts.rateLimited:
		failed.ErrorClass = decide.ErrRateLimit
		if at, ok := acpFutureReset(facts.resetsAt, time.Now()); ok {
			failed.ResetsAt = at
		} else {
			failed.ResetUnknown = true
		}
		failed.Evidence = evidence.Clean(evidence.Detail{Source: "grok_acp", Code: "rate_limited", ExitCode: exit})
	case facts.signInNeeded:
		failed.ErrorClass = decide.ErrAuth
		failed.Evidence = evidence.Clean(evidence.Detail{Source: "grok_acp", Code: "unauthenticated", ExitCode: exit})
	}
	return failed
}

func grokHome(env map[string]string) string {
	home := env["GROK_HOME"]
	if home == "" {
		home = os.Getenv("GROK_HOME")
	}
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil || user == "" {
			return ""
		}
		home = filepath.Join(user, ".grok")
	}
	return filepath.Clean(home)
}

func GrokStoredLogin(env map[string]string) bool {
	home := grokHome(env)
	if home == "" {
		return false
	}
	info, err := os.Lstat(filepath.Join(home, "auth.json"))
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func resetsMs(at time.Time) int64 {
	if at.IsZero() {
		return 0
	}
	return at.UnixMilli()
}
