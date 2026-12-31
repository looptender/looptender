package runner

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/billingenv"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
)

var claudeSessionTotalVersions = []string{"2.1.337", "2.1.341", "2.1.346", "2.1.354", "2.1.355", "2.1.357", "2.1.358"}

var claudeSpec = &Spec{
	Name:                 "claude",
	Provider:             "claude-code",
	DefaultCLI:           "claude",
	AccountEnv:           "CLAUDE_CONFIG_DIR",
	SettingNames:         []string{"cli", "workdir", "model", "effort", "permission_mode", "max_budget_usd", "extra_args", "env"},
	Prompt:               PromptStdin,
	MaxOutput:            8 << 20,
	Capabilities:         Capabilities{ExactResume: true, Stoppable: true, StructuredErrors: true, TurnSpend: true, TellsTurnEnd: true, ReportsReset: true},
	SessionTotalVersions: claudeSessionTotalVersions,
	Argv:                 func(set Settings, session, _ string) []string { return claudeArgv(set, session) },
	Read: func(turn Status) Reading {
		credSource := ParseClaudeCredentialSource(turn.Stdout)
		r, ok := ParseClaudeResult(turn.Stdout)
		if !ok {
			return Reading{Class: decide.ErrUnknown, CredentialSource: credSource, UnrecognizedShapes: claudeFormat(turn)}
		}
		stream := parseClaudeStreamError(turn.Stdout)
		class := adapter.Prefer(r.Class(), stream.class)
		if r.IsError && class == decide.ErrUnknown && credSource == "none" {
			class = decide.ErrAuth
		}
		turnTokens, sessionTokens := r.tokens()
		completed := !r.IsError && class == decide.ErrUnknown && turn.ExitCode == 0
		ev := r.evidence(turn)
		if r.Class() == decide.ErrUnknown && stream.code != "" && ev.Code == "unavailable" {
			ev.Code = stream.code
			ev = evidence.Clean(ev)
		}
		ev.Code = evidence.Code(decide.WidestRestrictionCode(ev.Code, stream.code))
		var resetsAt *time.Time
		if !completed && class == decide.ErrRateLimit && stream.resetsAt != nil {
			t := stream.resetsAt.UTC()
			resetsAt = &t
		}
		return Reading{Session: r.SessionID, Completed: completed, EndedNormally: r.endedNormally() && completed, Class: class, Unfamiliar: r.unfamiliar(ev.HTTPStatus, stream.unknownCode), ResetsAt: resetsAt, Evidence: ev, CostUSD: r.cost(), Models: r.models(), TurnTokens: turnTokens, SessionTokens: sessionTokens, NoUsage: r.noUsage(completed), CapCrossedAtOnce: r.capCrossedAtOnce(), CredentialSource: credSource, UnrecognizedShapes: append(r.UnrecognizedShapes(), claudeFormat(turn)...)}
	},
	ReadLedgerUsage: func(turn Status) *adapter.TurnUsage {
		r, ok := ParseClaudeResult(turn.Stdout)
		if !ok {
			return nil
		}
		return r.TurnUsage()
	},
	Probe: ProbeSpec{
		Command: func(p ProbeRequest) ([]string, string) {
			argv := []string{p.CLI, "-p", p.Prompt, "--output-format", "stream-json", "--verbose", "--no-session-persistence",
				"--restricted", "--strict-mcp-config", "--tools", "", "--max-turns", "1"}
			if p.Model != "" {
				argv = append(argv, "--model", p.Model)
			}
			return argv, ""
		},
		Judge:       judgeClaudeProbe,
		Trim:        dropClaudeInit,
		Usage:       ClaudeUsageReadings,
		UsageSource: "claude_rate_limit_event",
	},
}

func NewClaude(cfg config.Claude, dir string) *Headless {
	h, _ := New(config.Agent{Adapter: claudeSpec.Name, Claude: &cfg}, dir)
	return h
}

type ClaudeResult struct {
	Type           string `json:"type"`
	Subtype        string `json:"subtype"`
	IsError        bool   `json:"is_error"`
	SessionID      string `json:"session_id"`
	APIErrorStatus any    `json:"api_error_status"`
	APIError       string `json:"api_error"`
	TerminalReason string `json:"terminal_reason"`
	StopReason     string `json:"stop_reason"`

	TotalCostUSD json.RawMessage `json:"total_cost_usd"`
	Usage        json.RawMessage `json:"usage"`
	ModelUsage   json.RawMessage `json:"modelUsage"`
}

type claudeTurnTokens struct {
	Input         float64 `json:"input_tokens"`
	Output        float64 `json:"output_tokens"`
	CacheRead     float64 `json:"cache_read_input_tokens"`
	CacheCreation float64 `json:"cache_creation_input_tokens"`
}

func (u claudeTurnTokens) sum() float64 { return u.Input + u.Output + u.CacheRead + u.CacheCreation }

func (r ClaudeResult) noUsage(completed bool) string {
	var u claudeTurnTokens
	switch {
	case json.Unmarshal(r.Usage, &u) == nil && u.sum() > 0:
		return ""
	case r.capCrossedAtOnce():
		return ""
	case completed || r.Refused():
		return decide.NoUsage
	case r.answered():
		return decide.NoUsageAfterError
	}
	return ""
}

func (r ClaudeResult) capCrossedAtOnce() bool {
	var u claudeTurnTokens
	if r.Subtype != "error_max_budget_usd" || json.Unmarshal(r.Usage, &u) != nil || u.sum() > 0 {
		return false
	}
	cost := r.cost()
	_, session := r.tokens()
	return cost != nil && *cost > 0 && session > 0
}

func (r ClaudeResult) answered() bool {
	var models map[string]struct {
		Basis string `json:"costBasis"`
	}
	if json.Unmarshal(r.ModelUsage, &models) != nil {
		return false
	}
	for _, m := range models {
		if m.Basis != "" {
			return true
		}
	}
	return false
}

func (r ClaudeResult) tokens() (turn, session float64) {
	var u claudeTurnTokens
	var models map[string]struct {
		Input         float64 `json:"inputTokens"`
		Output        float64 `json:"outputTokens"`
		CacheRead     float64 `json:"cacheReadInputTokens"`
		CacheCreation float64 `json:"cacheCreationInputTokens"`
	}
	if json.Unmarshal(r.Usage, &u) != nil || json.Unmarshal(r.ModelUsage, &models) != nil {
		return 0, 0
	}
	for _, m := range models {
		session += m.Input + m.Output + m.CacheRead + m.CacheCreation
	}
	return u.sum(), session
}

const MaxTurnCostUSD = 1_000_000.0

func SanitizeCostUSD(v *float64) *float64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) || *v < 0 || *v > MaxTurnCostUSD {
		return nil
	}
	c := *v
	return &c
}

func (r ClaudeResult) cost() *float64 {
	var v *float64
	if json.Unmarshal(r.TotalCostUSD, &v) != nil {
		return nil
	}
	return SanitizeCostUSD(v)
}

func (r ClaudeResult) TurnUsage() *adapter.TurnUsage {
	var out adapter.TurnUsage
	var u map[string]json.RawMessage
	if json.Unmarshal(r.Usage, &u) == nil {
		for key, dst := range map[string]**int64{
			"input_tokens":                &out.Input,
			"cache_read_input_tokens":     &out.CachedInput,
			"cache_creation_input_tokens": &out.CacheWriteInput,
			"output_tokens":               &out.Output,
		} {
			*dst = tokenCount(u[key])
		}
	}
	out.CostUSD = r.cost()
	if out.Input == nil && out.CachedInput == nil && out.CacheWriteInput == nil && out.Output == nil && out.ReasoningOutput == nil && out.CostUSD == nil {
		return nil
	}
	return &out
}

func (r ClaudeResult) endedNormally() bool {
	return r.Subtype == "success" && !r.IsError && r.APIErrorStatus == nil && r.APIError == "" &&
		(r.TerminalReason == "" || r.TerminalReason == "completed") && r.StopReason == "end_turn"
}

func (r ClaudeResult) models() map[string]ModelCost {
	var models map[string]struct {
		USD   float64 `json:"costUSD"`
		Basis string  `json:"costBasis"`
	}
	if json.Unmarshal(r.ModelUsage, &models) != nil || models == nil {
		return nil
	}
	out := make(map[string]ModelCost, len(models))
	for name, m := range models {
		c := ModelCost{USD: m.USD}
		switch m.Basis {
		case "list":
			c.Basis = decide.PriceListed
		case "unknown":
			c.Basis = decide.PriceGuessed
		}
		out[name] = c
	}
	return out
}

func (r ClaudeResult) Refused() bool { return r.StopReason == "refusal" }

func (r ClaudeResult) UnrecognizedShapes() []adapter.UnrecognizedShape {
	var out []adapter.UnrecognizedShape
	if r.Subtype != "" && !knownClaudeSubtype(r.Subtype) && adapter.ClassifyCode(r.Subtype) == decide.ErrUnknown {
		out = append(out, adapter.UnrecognizedShape{Source: "claude_result", Kind: "enum_value", Key: "subtype:" + r.Subtype})
	}
	if r.StopReason != "" && !knownClaudeStopReason(r.StopReason) {
		out = append(out, adapter.UnrecognizedShape{Source: "claude_result", Kind: "enum_value", Key: "stop_reason:" + r.StopReason})
	}
	if r.TerminalReason != "" && !knownClaudeTerminalReason(r.TerminalReason) && adapter.ClassifyCode(r.TerminalReason) == decide.ErrUnknown {
		out = append(out, adapter.UnrecognizedShape{Source: "claude_result", Kind: "enum_value", Key: "terminal_reason:" + r.TerminalReason})
	}
	if r.APIError != "" && adapter.ClassifyCode(r.APIError) == decide.ErrUnknown {
		out = append(out, adapter.UnrecognizedShape{Source: "claude_result", Kind: "error_code", Key: "api_error:" + r.APIError})
	}
	return out
}

func knownClaudeSubtype(v string) bool {
	switch v {
	case "success", "error_during_execution", "error_max_turns", "error_max_budget_usd", "error_max_structured_output_retries":
		return true
	}
	return false
}

func knownClaudeStopReason(v string) bool {
	switch v {
	case "end_turn", "max_tokens", "stop_sequence", "tool_use", "pause_turn", "refusal", "model_context_window_exceeded":
		return true
	}
	return false
}

func knownClaudeTerminalReason(v string) bool {
	switch v {
	case "completed", "aborted_streaming", "aborted_tools", "max_turns", "blocking_limit", "rapid_refill_breaker", "prompt_too_long", "image_error", "model_error", "stop_hook_prevented", "hook_stopped", "tool_deferred", "api_error", "budget_exhausted":
		return true
	}
	return false
}

func ParseClaudeCredentialSource(stdout []byte) string {
	source := ""
	parsed := false
	for _, line := range bytes.Split(bytes.TrimSpace(stdout), []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		if s, ok := parseClaudeInitCredentialSource(line); ok {
			source = s
			parsed = true
		}
	}
	if !parsed {
		if whole := bytes.TrimSpace(stdout); len(whole) > 0 && whole[0] == '{' {
			if s, ok := parseClaudeInitCredentialSource(whole); ok {
				source = s
			}
		}
	}
	return source
}

func parseClaudeInitCredentialSource(raw []byte) (string, bool) {
	var ev struct {
		Type         string          `json:"type"`
		Subtype      string          `json:"subtype"`
		APIKeySource json.RawMessage `json:"apiKeySource"`
	}
	if json.Unmarshal(raw, &ev) != nil || ev.Type != "system" || ev.Subtype != "init" {
		return "", false
	}
	var s string
	if json.Unmarshal(ev.APIKeySource, &s) != nil {
		return "", true
	}
	return sanitizeClaudeCredentialSource(s), true
}

func sanitizeClaudeCredentialSource(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "none":
		return "none"
	case "user":
		return "user"
	case "project":
		return "project"
	case "org":
		return "org"
	case "temporary":
		return "temporary"
	case "oauth":
		return "oauth"
	case "apikeyhelper":
		return "apiKeyHelper"
	case "anthropic_api_key":
		return "ANTHROPIC_API_KEY"
	case "env":
		return "env"
	case "bedrock":
		return "bedrock"
	case "vertex":
		return "vertex"
	case "foundry":
		return "foundry"
	default:
		return ""
	}
}

func ParseClaudeResult(stdout []byte) (ClaudeResult, bool) {
	r, _, ok := claudeResult(stdout)
	return r, ok
}

func ClaudeResultLine(stdout []byte) ([]byte, bool) {
	_, line, ok := claudeResult(stdout)
	return line, ok
}

func claudeResult(stdout []byte) (ClaudeResult, []byte, bool) {
	var r ClaudeResult
	lines := bytes.Split(bytes.TrimSpace(stdout), []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		if json.Unmarshal(lines[i], &r) == nil && r.Type == "result" {
			return r, lines[i], true
		}
	}
	if whole := bytes.TrimSpace(stdout); json.Unmarshal(whole, &r) == nil && r.Type == "result" {
		return r, whole, true
	}
	return r, nil, false
}

func (r ClaudeResult) Class() decide.ErrorClass {
	status := ""
	switch v := r.APIErrorStatus.(type) {
	case float64:
		status = strconv.Itoa(int(v))
	case string:
		status = v
	}
	refused := decide.ErrUnknown
	if r.Refused() {
		refused = decide.ErrRefused
	}
	return adapter.Prefer(refused, adapter.Classify(status, r.APIError), adapter.Classify(r.TerminalReason, r.Subtype))
}

func (r ClaudeResult) unfamiliar(status *int, streamCode string) decide.UnfamiliarError {
	var category, reason string
	if !knownClaudeSubtype(r.Subtype) {
		category = r.Subtype
	}
	if !knownClaudeTerminalReason(r.TerminalReason) {
		reason = r.TerminalReason
	}
	return adapter.Unfamiliar(status, category, r.APIError, reason, streamCode)
}

func claudeSettings(a config.Agent) (Settings, bool) {
	c := a.Claude
	if c == nil {
		return Settings{}, false
	}
	set := Settings{CLI: c.CLI, Workdir: c.Workdir, Model: c.Model, Env: c.Env, ExtraArgs: c.ExtraArgs, Options: map[string]string{}, Unset: ClaudeInheritedBilling()}
	if c.Effort != "" {
		set.Options["effort"] = c.Effort
	}
	if c.PermissionMode != "" {
		set.Options["permission_mode"] = c.PermissionMode
	}
	if c.MaxBudgetUSD > 0 {
		set.Options["max_budget_usd"] = strconv.FormatFloat(c.MaxBudgetUSD, 'f', -1, 64)
	}
	return set, true
}

func ClaudeInheritedBilling() []string {
	var names []string
	for _, v := range billingenv.Claude {
		if !v.Routing {
			names = append(names, v.Name)
		}
	}
	return names
}

func claudeArgv(set Settings, session string) []string {
	args := []string{set.CLI, "-p", "--output-format", "json"}
	if set.Model != "" {
		args = append(args, "--model", set.Model)
	}
	for _, o := range []struct{ key, flag string }{{"effort", "--effort"}, {"permission_mode", "--permission-mode"}, {"max_budget_usd", "--max-budget-usd"}} {
		if v := set.Options[o.key]; v != "" {
			args = append(args, o.flag, v)
		}
	}
	if session != "" {
		args = append(args, "--resume", session)
	}
	return append(args, set.ExtraArgs...)
}

func ClaudeUsageReadings(stdout []byte) []UsageReading {
	var windows []UsageReading
	for _, line := range bytes.Split(stdout, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var event struct {
			Type string `json:"type"`
			Info struct {
				Windows map[string]json.RawMessage `json:"unifiedWindows"`
			} `json:"rate_limit_info"`
		}
		if json.Unmarshal(line, &event) != nil || event.Type != "rate_limit_event" {
			continue
		}
		for key, raw := range event.Info.Windows {
			var w struct {
				Utilization json.RawMessage `json:"utilization"`
				ResetsAt    json.RawMessage `json:"resetsAt"`
				Status      json.RawMessage `json:"status"`
			}
			var used float64
			if json.Unmarshal(raw, &w) != nil || json.Unmarshal(w.Utilization, &used) != nil || string(w.Utilization) == "null" {
				continue
			}
			window := UsageReading{Key: key, Used: used, ResetsAt: parseClaudeUnixSeconds(w.ResetsAt)}
			var status string
			if json.Unmarshal(w.Status, &status) == nil {
				window.Status = status
			}
			windows = append(windows, window)
		}
	}
	return windows
}

type claudeStreamError struct {
	class    decide.ErrorClass
	code     string
	detail   string
	resetsAt *time.Time

	unknownCode string
}

func (e *claudeStreamError) merge(class decide.ErrorClass, code, detail string, resetsAt *time.Time) {
	prev := e.class
	next := adapter.Prefer(prev, class)
	if next != prev || (e.code == "" && code != "") || (next == class && decide.WidestRestrictionCode(e.code, code) != e.code) {
		e.class = next
		if next == class {
			e.code = code
			e.detail = detail
		}
	}
	if resetsAt != nil && (e.resetsAt == nil || resetsAt.After(*e.resetsAt)) {
		t := *resetsAt
		e.resetsAt = &t
	}
}

func parseClaudeUnixSeconds(raw json.RawMessage) *time.Time {
	var resets float64
	if json.Unmarshal(raw, &resets) == nil && resets > 0 && resets < 1e11 {
		t := time.Unix(int64(resets), 0).UTC()
		return &t
	}
	return nil
}

func parseClaudeStreamError(stdout []byte) claudeStreamError {
	out := claudeStreamError{class: decide.ErrUnknown}
	parsed := false
	for _, line := range bytes.Split(bytes.TrimSpace(stdout), []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		if parseClaudeStreamObject(line, &out) {
			parsed = true
		}
	}
	if !parsed {
		if whole := bytes.TrimSpace(stdout); len(whole) > 0 && whole[0] == '{' {
			parseClaudeStreamObject(whole, &out)
		}
	}
	return out
}

func parseClaudeStreamObject(raw []byte, out *claudeStreamError) bool {
	var ev struct {
		Type          string          `json:"type"`
		Error         json.RawMessage `json:"error"`
		RateLimitInfo struct {
			Status         string                     `json:"status"`
			ResetsAt       json.RawMessage            `json:"resetsAt"`
			UnifiedWindows map[string]json.RawMessage `json:"unifiedWindows"`
		} `json:"rate_limit_info"`
	}
	if json.Unmarshal(raw, &ev) != nil || ev.Type == "" {
		return false
	}
	switch ev.Type {
	case "rate_limit_event":
		if strings.TrimSpace(ev.RateLimitInfo.Status) == "rejected" {
			out.merge(decide.ErrRateLimit, "rate_limit", "rate_limit_event=rejected", parseClaudeUnixSeconds(ev.RateLimitInfo.ResetsAt))
		}
		for _, wraw := range ev.RateLimitInfo.UnifiedWindows {
			var w struct {
				Status   json.RawMessage `json:"status"`
				ResetsAt json.RawMessage `json:"resetsAt"`
			}
			var status string
			if json.Unmarshal(wraw, &w) != nil || json.Unmarshal(w.Status, &status) != nil {
				continue
			}
			if strings.TrimSpace(status) == "rejected" {
				out.merge(decide.ErrRateLimit, "rate_limit", "rate_limit_event=rejected", parseClaudeUnixSeconds(w.ResetsAt))
			}
		}
	case "assistant":
		var errCode string
		if json.Unmarshal(ev.Error, &errCode) == nil {
			if cl := adapter.ClassifyCode(errCode); cl != decide.ErrUnknown {
				trimmed := strings.TrimSpace(errCode)
				out.merge(cl, strings.ToLower(trimmed), "assistant_error="+trimmed, nil)
			} else {
				out.unknownCode = errCode
			}
		}
	}
	return true
}

func judgeClaudeProbe(stdout []byte, code int) ProbeVerdict {
	var v ProbeVerdict
	r, ok := ParseClaudeResult(stdout)
	var extra struct {
		CredentialExpiresAt time.Time `json:"credential_expires_at"`
	}
	if line, found := ClaudeResultLine(stdout); found && json.Unmarshal(line, &extra) == nil && !extra.CredentialExpiresAt.IsZero() {
		t := extra.CredentialExpiresAt
		v.CredentialExpiresAt = &t
	}
	stream := parseClaudeStreamError(stdout)
	class := adapter.Prefer(r.Class(), stream.class)
	switch {
	case !ok:
		v.Class, v.Detail = decide.ErrUnknown, "no result object"
	case class == decide.ErrRestricted:
		v.Class, v.Detail = class, "subtype="+r.Subtype
		if r.Class() == decide.ErrUnknown && stream.detail != "" {
			v.Detail += " " + stream.detail
		}
	case r.Refused():
		v.Class, v.Detail = decide.ErrRefused, "stop_reason=refusal"
	case class != decide.ErrUnknown:
		v.Class, v.Detail = class, "subtype="+r.Subtype
		if r.Class() == decide.ErrUnknown && stream.detail != "" {
			v.Detail += " " + stream.detail
		}
	case !r.IsError && code == 0:
		v.OK, v.Detail = true, "subtype="+r.Subtype
	default:
		v.Class, v.Detail = class, "subtype="+r.Subtype
	}
	if !v.OK && r.APIError != "" {
		v.Detail += " api_error=" + r.APIError
	}
	if !v.OK && v.Class == decide.ErrRateLimit && stream.resetsAt != nil {
		t := stream.resetsAt.UTC()
		v.ResetsAt = &t
	}
	return v
}

func dropClaudeInit(stdout []byte) []byte {
	var kept [][]byte
	for _, line := range bytes.Split(stdout, []byte("\n")) {
		var event struct {
			Type    string `json:"type"`
			Subtype string `json:"subtype"`
		}
		if json.Unmarshal(line, &event) == nil && event.Type == "system" && event.Subtype == "init" {
			continue
		}
		kept = append(kept, line)
	}
	return bytes.Join(kept, []byte("\n"))
}

func (r ClaudeResult) evidence(st Status) evidence.Detail {
	d := runnerEvidence(st)
	d.Source = "claude_result"
	d.Category = r.Subtype
	d.Code = r.TerminalReason
	if r.Refused() {
		d.Code = "refusal"
	}
	if evidence.Code(d.Code) == "unavailable" {
		d.Code = r.APIError
	}
	if evidence.Code(d.Code) == "unavailable" {
		d.Code = r.Subtype
	}
	d.Code = decide.WidestRestrictionCode(d.Code, r.TerminalReason, r.APIError, r.Subtype)
	switch v := r.APIErrorStatus.(type) {
	case float64:
		if v >= 100 && v <= 599 && v == float64(int(v)) {
			d.HTTPStatus = evidence.Number(int(v))
		}
	case string:
		if n, err := strconv.Atoi(v); err == nil {
			d.HTTPStatus = evidence.Number(n)
		} else if evidence.Code(v) != "unavailable" {
			d.Code = decide.WidestRestrictionCode(v, d.Code)
		}
	}
	return evidence.Clean(d)
}
