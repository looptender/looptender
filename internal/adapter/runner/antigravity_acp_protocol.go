package runner

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
)

const (
	antigravityACPFrameLimit       = 1 << 20
	antigravityACPPermissionLimit  = 64
	antigravityACPReadyUpdateLimit = 256
	antigravityACPCancelFrameLimit = 1024
	antigravityACPConfigLimit      = 64
	antigravityACPQuotaUpdateLimit = 256
	acpIgnoredNotificationLimit    = 256
	acpCustomRequestLimit          = 16
	acpMethodNotFoundCode          = -32601
	acpUnknownUpdateLimit          = 16384
	acpUnknownKindNameLimit        = 16
	acpUnknownKindNameBytes        = 32
	acpSessionNotFoundCode         = -32002
)

type AntigravityACPSettings struct {
	Model  string
	Effort string
	Mode   string
}

type AntigravityACPOutcome struct {
	SessionID                  string
	NeedsUser                  bool
	TurnReturned               bool
	Failed                     bool
	Refused                    bool
	Model                      string
	ModelBlocked               bool
	ModeFailure                string
	PromptError                bool
	ErrorCode                  int
	QuotaExceeded              bool
	QuotaResetsAt              time.Time
	AuthRequired               bool
	SessionNotFound            bool
	NoSessionCapability        bool
	UnsupportedProtocolVersion bool
	OptionUnavailable          bool
	UnknownKinds               []string
	UnnamedKinds               bool
	Unopenable                 bool
}

type AntigravityACPGate struct {
	phase              string
	saved              string
	out                AntigravityACPOutcome
	readyUpdates       int
	cancelFrames       int
	permissions        map[string]bool
	pending            [][2]string
	model              string
	wantModel          string
	wantMode           string
	modeConfirmed      bool
	quota              bool
	quotaUpdates       int
	ignored            int
	customRequests     int
	customReplyPending bool
	generic            bool
	loadOnly           bool
	confirmLost        bool
	cwd                string
	canLoad            bool
	loadFrames         int
	questions          bool
	genericWants       []acpGenericWant
	unknown            int
}

func NewGenericACPGate(saved string) (*AntigravityACPGate, error) {
	return NewGenericACPGateWith(saved, GenericACPSettings{})
}

func NewGenericACPGateWith(saved string, want GenericACPSettings) (*AntigravityACPGate, error) {
	if saved != "" && !acpIdentifier(saved) {
		return nil, errors.New("acp: invalid saved session identity")
	}
	if !want.check() {
		return nil, errors.New("acp: invalid model or effort setting")
	}
	g := &AntigravityACPGate{phase: "new", saved: saved, permissions: map[string]bool{}, generic: true, questions: true}
	if want.Model != "" {
		g.genericWants = append(g.genericWants, acpGenericWant{category: "model", value: want.Model})
	}
	if want.Effort != "" {
		g.genericWants = append(g.genericWants, acpGenericWant{category: "thought_level", value: want.Effort})
	}
	return g, nil
}

func NewAntigravityACPGate(saved string) (*AntigravityACPGate, error) {
	return NewAntigravityACPGateWith(saved, AntigravityACPSettings{})
}

func NewAntigravityACPGateWith(saved string, want AntigravityACPSettings) (*AntigravityACPGate, error) {
	if saved != "" && !acpIdentifier(saved) {
		return nil, errors.New("acp: invalid saved session identity")
	}
	if err := want.check(); err != nil {
		return nil, err
	}
	g := &AntigravityACPGate{phase: "new", saved: saved, permissions: map[string]bool{}, wantModel: want.Model, wantMode: want.Mode}
	if want.Model != "" {
		g.pending = append(g.pending, [2]string{"model", want.Model})
	}
	if want.Effort != "" {
		g.pending = append(g.pending, [2]string{"thought_level", want.Effort})
	}
	return g, nil
}

func (s AntigravityACPSettings) check() error {
	if s.Mode != "" && !config.ValidAntigravityMode(s.Mode) {
		return errors.New(config.AntigravityModeError)
	}
	if (s.Model != "" && !config.ValidAntigravityOption(s.Model)) || (s.Effort != "" && !config.ValidAntigravityOption(s.Effort)) {
		return errors.New("acp: invalid model or effort setting")
	}
	if config.AntigravityOpusModel(s.Model) {
		return errors.New("acp: " + config.AntigravityOpusRefusal)
	}
	return nil
}

func (g *AntigravityACPGate) fail() error {
	g.out.Failed, g.out.TurnReturned = true, false
	g.phase = "failed"
	return errors.New("acp: unsupported or invalid protocol evidence")
}

func (g *AntigravityACPGate) Outcome() AntigravityACPOutcome { return g.out }

func (g *AntigravityACPGate) End() AntigravityACPOutcome {
	if g.phase != "done" {
		_ = g.fail()
	}
	return g.out
}

func (g *AntigravityACPGate) Initialize() ([]byte, error) {
	if g.phase != "new" {
		return nil, g.fail()
	}
	capabilities := map[string]any{}
	if g.questions {
		capabilities["elicitation"] = map[string]any{"form": map[string]any{}}
	}
	b, err := acpRequest("keepgoing-init", "initialize", map[string]any{
		"protocolVersion": 1, "clientCapabilities": capabilities,
		"clientInfo": map[string]string{"name": "keepgoing", "version": "unreleased"},
	})
	if err != nil {
		return nil, g.fail()
	}
	g.phase = "initializing"
	return b, nil
}

func (g *AntigravityACPGate) OpenSession(cwd string) ([]byte, error) {
	if g.phase != "initialized" {
		return nil, g.fail()
	}
	b, err := acpOpenSessionFrame(g.saved, cwd, g.loadOnly)
	if err != nil {
		return nil, g.fail()
	}
	g.cwd = cwd
	g.phase = "opening"
	return b, nil
}

func acpOpenSessionFrame(saved, cwd string, load bool) ([]byte, error) {
	if len(cwd) > antigravityACPFrameLimit || !filepath.IsAbs(cwd) || !utf8.ValidString(cwd) || strings.ContainsRune(cwd, 0) {
		return nil, errors.New("acp: invalid working directory")
	}
	method := "session/new"
	params := map[string]any{"cwd": cwd, "mcpServers": []any{}}
	if saved != "" {
		method = "session/resume"
		if load {
			method = "session/load"
		}
		params["sessionId"] = saved
	}
	return acpRequest("keepgoing-open", method, params)
}

func (g *AntigravityACPGate) ConfirmLost() ([]byte, error) {
	if g.phase != "resume-failed" {
		return nil, g.fail()
	}
	b, err := acpRequest("keepgoing-load", "session/load", map[string]any{"sessionId": g.saved, "cwd": g.cwd, "mcpServers": []any{}})
	if err != nil {
		return nil, g.fail()
	}
	g.phase = "confirming"
	return b, nil
}

func (g *AntigravityACPGate) Configure() ([]byte, error) {
	if g.phase != "configuring" || len(g.pending) == 0 {
		return nil, g.fail()
	}
	option := g.pending[0]
	b, err := acpRequest("keepgoing-config", "session/set_config_option", map[string]string{
		"sessionId": g.out.SessionID, "configId": option[0], "value": option[1],
	})
	if err != nil {
		return nil, g.fail()
	}
	g.phase = "setting"
	return b, nil
}

const AntigravityModeUnavailable = "Antigravity does not offer the configured antigravity.mode."

const AntigravityModeFailure = "Antigravity could not confirm antigravity.mode. Check the route or set default to reset the saved mode."

func (g *AntigravityACPGate) failMode() error {
	g.out.ModeFailure = "mode_not_confirmed"
	_ = g.fail()
	return errors.New(AntigravityModeFailure)
}

func (g *AntigravityACPGate) acceptsMode(mode string) bool {
	if g.wantMode == "" {
		return mode == "default"
	}
	return config.ValidAntigravityMode(mode) && (!g.modeConfirmed || mode == g.wantMode)
}

func (g *AntigravityACPGate) checkMode(payload map[string]json.RawMessage, options map[string]string) error {
	if value, ok := options["mode"]; ok && !g.acceptsMode(value) {
		return g.failMode()
	}
	if raw, ok := payload["modes"]; ok && string(raw) != "null" {
		state, err := cursorObject(raw)
		var current string
		if err != nil || !acpString(state, "currentModeId", &current) || !g.acceptsMode(current) {
			return g.failMode()
		}
	}
	if g.phase == "opening" && g.wantMode != "" {
		all, ok := acpGenericOptions(payload)
		mode, found := acpOptionByID(all, "mode")
		if !ok {
			return g.failMode()
		}
		if !found || !mode.offered[g.wantMode] {
			g.out.ModeFailure = "mode_unavailable"
			_ = g.fail()
			return errors.New(AntigravityModeUnavailable)
		}
	}
	return nil
}

func (g *AntigravityACPGate) settle(options map[string]string) error {
	kept := g.pending[:0]
	for _, option := range g.pending {
		if options[option[0]] != option[1] {
			kept = append(kept, option)
		}
	}
	g.pending = kept
	if len(g.pending) == 0 && g.wantMode != "" && !g.modeConfirmed {
		g.pending = append(g.pending, [2]string{"mode", g.wantMode})
	}
	if len(g.pending) > 0 {
		g.phase = "configuring"
		return nil
	}
	if !config.ValidAntigravityOption(g.model) || (g.wantModel != "" && g.model != g.wantModel) {
		return g.fail()
	}
	g.out.Model = g.model
	if config.AntigravityOpusModel(g.model) {
		err := g.fail()
		g.out.ModelBlocked = true
		return err
	}
	g.phase = "ready"
	return nil
}

func (g *AntigravityACPGate) modelUpdate(update map[string]json.RawMessage) error {
	options, ok := acpConfigOptions(update)
	if !ok {
		return g.fail()
	}
	if err := g.checkMode(update, options); err != nil {
		return err
	}
	model, reported := options["model"]
	if !reported || model == g.model {
		return nil
	}
	if g.out.Model == "" && g.phase != "ready" && g.phase != "prompting" && g.phase != "cancelling" {
		g.model = model
		return nil
	}
	err := g.fail()
	if config.AntigravityOpusModel(model) {
		g.out.ModelBlocked = true
	}
	return err
}

func acpErrorCode(raw json.RawMessage) (bool, int) {
	fields, err := cursorObject(raw)
	if err != nil {
		return false, 0
	}
	code, err := strconv.ParseInt(string(fields["code"]), 10, 32)
	if err != nil {
		return false, 0
	}
	return true, int(code)
}

func acpConfigOptions(payload map[string]json.RawMessage) (map[string]string, bool) {
	out := map[string]string{}
	raw, ok := payload["configOptions"]
	if !ok {
		return out, true
	}
	var options []json.RawMessage
	if json.Unmarshal(raw, &options) != nil || len(options) > antigravityACPConfigLimit {
		return nil, false
	}
	for _, rawOption := range options {
		option, err := cursorObject(rawOption)
		var id, value string
		if err != nil || !acpString(option, "id", &id) || !acpIdentifier(id) {
			return nil, false
		}
		if _, seen := out[id]; seen {
			return nil, false
		}
		if acpString(option, "currentValue", &value) && config.ValidAntigravityOption(value) {
			out[id] = value
		} else {
			out[id] = ""
		}
	}
	return out, true
}

func (g *AntigravityACPGate) Prompt(text string) ([]byte, error) {
	if g.phase != "ready" {
		return nil, g.fail()
	}
	b, err := acpPromptFrame(g.out.SessionID, text)
	if err != nil {
		return nil, g.fail()
	}
	g.phase = "prompting"
	return b, nil
}

func acpPromptFrame(session, text string) ([]byte, error) {
	if !utf8.ValidString(text) || len(text) > antigravityACPFrameLimit {
		return nil, errors.New("acp: invalid prompt")
	}
	return acpRequest("keepgoing-prompt", "session/prompt", map[string]any{
		"sessionId": session, "prompt": []any{map[string]string{"type": "text", "text": text}},
	})
}

func (g *AntigravityACPGate) Receive(frame []byte) ([][]byte, error) {
	if g.phase == "new" || g.phase == "failed" || g.phase == "done" || len(frame) > antigravityACPFrameLimit || !utf8.Valid(frame) {
		return nil, g.fail()
	}
	if g.phase == "cancelling" {
		if g.cancelFrames >= antigravityACPCancelFrameLimit {
			return nil, g.fail()
		}
		g.cancelFrames++
	}
	fields, err := cursorObject(frame)
	if err != nil || !acpStringEquals(fields, "jsonrpc", "2.0") {
		return nil, g.fail()
	}
	_, method := fields["method"]
	_, result := fields["result"]
	_, rpcError := fields["error"]
	_, params := fields["params"]
	id, hasID := fields["id"]
	if method {
		var name string
		if result || rpcError || !acpString(fields, "method", &name) || name == "" {
			return nil, g.fail()
		}
		if !hasID && !acpHandledMethod(name) {
			return nil, g.ignoreNotification(fields["params"])
		}
		if hasID && strings.HasPrefix(name, "_") {
			return g.refuseCustomRequest(id)
		}
		if !params {
			return nil, g.fail()
		}
		if name == "quota/status_update" {
			return nil, g.quotaUpdate(hasID, fields["params"])
		}
		return g.receiveMethod(fields, id, hasID)
	}
	if !hasID || result == rpcError || params {
		return nil, g.fail()
	}
	var request string
	if json.Unmarshal(id, &request) != nil {
		return nil, g.fail()
	}
	want := map[string]string{"initializing": "keepgoing-init", "opening": "keepgoing-open", "confirming": "keepgoing-load", "setting": "keepgoing-config", "prompting": "keepgoing-prompt", "cancelling": "keepgoing-prompt"}[g.phase]
	if want == "" || request != want {
		return nil, g.fail()
	}
	if rpcError {
		if !g.generic && g.phase == "setting" && len(g.pending) > 0 && g.pending[0][0] == "mode" {
			return nil, g.failMode()
		}
		if g.generic && len(g.permissions) == 0 {
			ok, code := acpErrorCode(fields["error"])
			if ok {
				switch {
				case g.phase == "opening" && g.saved != "" && code == acpSessionNotFoundCode:
					g.out.SessionNotFound = true
				case code == acpAuthRequiredCode && (g.phase == "initializing" || g.phase == "opening" || g.phase == "prompting"):
					g.out.AuthRequired = true
				case g.phase == "prompting":
					g.out.PromptError, g.out.ErrorCode = true, code
					if g.quota && code == acpQuotaExceededCode {
						g.out.QuotaExceeded = true
						if body, err := cursorObject(fields["error"]); err == nil {
							g.out.QuotaResetsAt, _ = acpQuotaReset(body)
						}
					}
				}
			}
		} else if ok, code := acpErrorCode(fields["error"]); g.phase == "confirming" {
			g.out.SessionNotFound = ok && code == acpSessionNotFoundCode
			g.out.Unopenable = ok && code != acpSessionNotFoundCode && code != acpAuthRequiredCode
		} else if ok && code == acpAuthRequiredCode && len(g.permissions) == 0 && g.phase != "cancelling" {
			g.out.AuthRequired = true
		} else if ok && g.phase == "opening" && g.saved != "" && g.confirmLost && g.canLoad {
			g.phase = "resume-failed"
			return nil, nil
		} else if g.phase == "prompting" && len(g.permissions) == 0 {
			g.out.PromptError, g.out.ErrorCode = acpErrorCode(fields["error"])
			if g.quota && g.out.PromptError && g.out.ErrorCode == acpQuotaExceededCode {
				g.out.QuotaExceeded = true
				if body, err := cursorObject(fields["error"]); err == nil {
					g.out.QuotaResetsAt, _ = acpQuotaReset(body)
				}
			}
		}
		return nil, g.fail()
	}
	if g.phase == "confirming" {
		return nil, g.fail()
	}
	rawResult := fields["result"]
	if g.replaying() && string(rawResult) == "null" {
		rawResult = json.RawMessage("{}")
	}
	payload, err := cursorObject(rawResult)
	if err != nil {
		return nil, g.fail()
	}
	switch g.phase {
	case "initializing":
		var version int
		if json.Unmarshal(payload["protocolVersion"], &version) != nil {
			return nil, g.fail()
		}
		if version != 1 {
			g.out.UnsupportedProtocolVersion = true
			return nil, g.fail()
		}
		capabilities, err := cursorObject(payload["agentCapabilities"])
		if err != nil {
			return nil, g.fail()
		}
		resume := false
		if rawSessions, advertised := capabilities["sessionCapabilities"]; advertised || !g.generic {
			sessions, err := cursorObject(rawSessions)
			if err != nil {
				return nil, g.fail()
			}
			_, err = cursorObject(sessions["resume"])
			resume = err == nil
			_, err = cursorObject(sessions["load"])
			g.canLoad = err == nil
		}
		g.loadOnly = g.generic && !resume && string(capabilities["loadSession"]) == "true"
		g.canLoad = g.canLoad || string(capabilities["loadSession"]) == "true"
		if !resume && !g.loadOnly {
			g.out.NoSessionCapability = true
			return nil, g.fail()
		}
		_, err = cursorObject(capabilities["quota"])
		g.quota = err == nil
		g.phase = "initialized"
	case "opening":
		session := g.saved
		if g.saved == "" {
			if !acpString(payload, "sessionId", &session) || !acpIdentifier(session) {
				return nil, g.fail()
			}
		} else if _, ok := payload["sessionId"]; ok && !acpStringEquals(payload, "sessionId", session) {
			return nil, g.fail()
		}
		if g.generic {
			g.out.SessionID = session
			if len(g.genericWants) == 0 {
				g.phase = "ready"
				break
			}
			if err := g.resolveGenericOptions(payload); err != nil {
				return nil, err
			}
			break
		}
		options, ok := acpConfigOptions(payload)
		if !ok {
			return nil, g.fail()
		}
		if err := g.checkMode(payload, options); err != nil {
			return nil, err
		}
		g.out.SessionID, g.model = session, options["model"]
		if err := g.settle(options); err != nil {
			return nil, err
		}
	case "setting":
		if g.generic {
			if err := g.settleGenericOption(payload); err != nil {
				return nil, err
			}
			break
		}
		options, ok := acpConfigOptions(payload)
		if len(g.pending) > 0 && g.pending[0][0] == "mode" {
			if !ok || options["mode"] != g.wantMode {
				return nil, g.failMode()
			}
			g.modeConfirmed = true
		}
		if err := g.checkMode(payload, options); err != nil {
			return nil, err
		}
		if !ok || len(g.pending) == 0 || options[g.pending[0][0]] != g.pending[0][1] {
			return nil, g.fail()
		}
		if v, reported := options["model"]; reported {
			g.model = v
		}
		if err := g.settle(options); err != nil {
			return nil, err
		}
	case "prompting", "cancelling":
		var reason string
		if !acpString(payload, "stopReason", &reason) {
			return nil, g.fail()
		}
		switch reason {
		case "end_turn", "max_tokens", "max_turn_requests", "refusal", "cancelled":
			g.out.TurnReturned = reason == "end_turn" && !g.out.NeedsUser
			g.out.Refused = reason == "refusal"
			g.phase = "done"
		default:
			return nil, g.fail()
		}
	}
	return nil, nil
}

func acpNameableKind(kind string) bool {
	if kind == "" || len(kind) > acpUnknownKindNameBytes {
		return false
	}
	for i := 0; i < len(kind); i++ {
		c := kind[i]
		if !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') && c != '_' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

func (g *AntigravityACPGate) noteUnknownKind(kind string) {
	if slices.Contains(g.out.UnknownKinds, kind) {
		return
	}
	if !acpNameableKind(kind) || len(g.out.UnknownKinds) >= acpUnknownKindNameLimit {
		g.out.UnnamedKinds = true
		return
	}
	g.out.UnknownKinds = append(g.out.UnknownKinds, kind)
}

func (g *AntigravityACPGate) replaying() bool {
	return g.loadOnly && g.phase == "opening" && g.saved != ""
}

func acpHandledMethod(method string) bool {
	switch method {
	case "session/update", "session/request_permission", "quota/status_update":
		return true
	}
	return false
}

func acpNotificationParams(raw json.RawMessage) bool {
	return len(raw) == 0 || raw[0] == '{' || raw[0] == '[' || string(raw) == "null"
}

func (g *AntigravityACPGate) countDuringSetup(count *int, limit int) error {
	if g.phase == "prompting" || g.phase == "cancelling" {
		return nil
	}
	if *count >= limit {
		return g.fail()
	}
	*count++
	return nil
}

func (g *AntigravityACPGate) refuseCustomRequest(id json.RawMessage) ([][]byte, error) {
	if _, valid := acpRequestID(id); !valid || g.customRequests >= acpCustomRequestLimit {
		return nil, g.fail()
	}
	reply, err := acpEncode(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": acpMethodNotFoundCode, "message": "Method not found"}})
	if err != nil {
		return nil, g.fail()
	}
	g.customRequests++
	g.customReplyPending = true
	return [][]byte{reply}, nil
}

func (g *AntigravityACPGate) takeCustomReply() bool {
	pending := g.customReplyPending
	g.customReplyPending = false
	return pending
}

func (g *AntigravityACPGate) ignoreNotification(params json.RawMessage) error {
	if !acpNotificationParams(params) {
		return g.fail()
	}
	return g.countDuringSetup(&g.ignored, acpIgnoredNotificationLimit)
}

func (g *AntigravityACPGate) quotaUpdate(hasID bool, params json.RawMessage) error {
	if _, err := cursorObject(params); err != nil || hasID || !g.quota {
		return g.fail()
	}
	return g.countDuringSetup(&g.quotaUpdates, antigravityACPQuotaUpdateLimit)
}

func (g *AntigravityACPGate) receiveMethod(fields map[string]json.RawMessage, id json.RawMessage, hasID bool) ([][]byte, error) {
	if g.phase == "confirming" {
		params, err := cursorObject(fields["params"])
		if err != nil || hasID || !acpStringEquals(fields, "method", "session/update") || !acpStringEquals(params, "sessionId", g.saved) || g.loadFrames >= antigravityACPReadyUpdateLimit {
			return nil, g.fail()
		}
		g.loadFrames++
		return nil, nil
	}
	var method string
	setup := g.phase == "ready" || g.phase == "configuring" || g.phase == "setting" || (g.generic && g.phase == "opening" && g.saved != "")
	if !acpString(fields, "method", &method) || (!setup && g.phase != "prompting" && g.phase != "cancelling") {
		return nil, g.fail()
	}
	wantSession := g.out.SessionID
	if wantSession == "" && g.generic && g.phase == "opening" {
		wantSession = g.saved
	}
	params, err := cursorObject(fields["params"])
	if err != nil || !acpStringEquals(params, "sessionId", wantSession) {
		return nil, g.fail()
	}
	switch method {
	case "session/update":
		if hasID {
			return nil, g.fail()
		}
		if setup && !g.replaying() {
			if g.readyUpdates >= antigravityACPReadyUpdateLimit {
				return nil, g.fail()
			}
			g.readyUpdates++
		}
		update, err := cursorObject(params["update"])
		if err != nil {
			return nil, g.fail()
		}
		var kind string
		if !acpString(update, "sessionUpdate", &kind) {
			return nil, g.fail()
		}
		if kind == "current_mode_update" && !g.generic {
			var current string
			if !acpString(update, "currentModeId", &current) || !g.acceptsMode(current) {
				return nil, g.failMode()
			}
		}
		if kind == "config_option_update" {
			if g.generic {
				return nil, g.genericModelUpdate(update)
			}
			return nil, g.modelUpdate(update)
		}
		switch kind {
		case "user_message_chunk", "agent_message_chunk", "agent_thought_chunk", "tool_call", "tool_call_update", "plan", "available_commands_update", "current_mode_update", "config_option_update", "session_info_update", "usage_update":
			return nil, nil
		default:
			if !acpIdentifier(kind) || g.unknown >= acpUnknownUpdateLimit {
				return nil, g.fail()
			}
			g.unknown++
			g.noteUnknownKind(kind)
			return nil, nil
		}
	case "session/request_permission":
		if g.phase != "prompting" && g.phase != "cancelling" {
			return nil, g.fail()
		}
		key, valid := acpRequestID(id)
		if !hasID || !valid || g.permissions[key] || len(g.permissions) >= antigravityACPPermissionLimit {
			return nil, g.fail()
		}
		tool, err := cursorObject(params["toolCall"])
		var toolID string
		if err != nil || !acpString(tool, "toolCallId", &toolID) || !acpIdentifier(toolID) || !acpPermissionOptions(params["options"]) {
			return nil, g.fail()
		}
		g.permissions[key] = true
		return g.deferToPerson(id, map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}), nil
	case "elicitation/create":
		if !g.questions || (g.phase != "prompting" && g.phase != "cancelling") {
			return nil, g.fail()
		}
		key, valid := acpRequestID(id)
		if !hasID || !valid || g.permissions[key] || len(g.permissions) >= antigravityACPPermissionLimit || !acpStringEquals(params, "mode", "form") {
			return nil, g.fail()
		}
		g.permissions[key] = true
		return g.deferToPerson(id, map[string]string{"action": "cancel"}), nil
	default:
		return nil, g.fail()
	}
}

func (g *AntigravityACPGate) deferToPerson(id json.RawMessage, result any) [][]byte {
	g.out.NeedsUser, g.out.TurnReturned = true, false
	var frames [][]byte
	if g.phase != "cancelling" {
		cancel, _ := acpRequest("", "session/cancel", map[string]string{"sessionId": g.out.SessionID})
		frames = append(frames, cancel)
	}
	reply, _ := acpEncode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	frames = append(frames, reply)
	g.phase = "cancelling"
	return frames
}

func acpPermissionOptions(raw json.RawMessage) bool {
	var options []json.RawMessage
	if json.Unmarshal(raw, &options) != nil || len(options) == 0 || len(options) > 16 {
		return false
	}
	seen := map[string]bool{}
	for _, rawOption := range options {
		option, err := cursorObject(rawOption)
		var id, name, kind string
		if err != nil || !acpString(option, "optionId", &id) || !acpIdentifier(id) || seen[id] || !acpString(option, "name", &name) || !acpString(option, "kind", &kind) {
			return false
		}
		switch kind {
		case "allow_once", "allow_always", "reject_once", "reject_always":
		default:
			return false
		}
		seen[id] = true
	}
	return true
}

func acpIdentifier(s string) bool {
	if s == "" || len(s) > 256 || !utf8.ValidString(s) || strings.TrimSpace(s) == "" {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func acpRequestID(raw json.RawMessage) (string, bool) {
	var s string
	if acpString(map[string]json.RawMessage{"id": raw}, "id", &s) {
		return "s:" + s, acpIdentifier(s)
	}
	n, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil {
		return "", false
	}
	return "n:" + strconv.FormatInt(n, 10), true
}

func acpString(fields map[string]json.RawMessage, key string, value *string) bool {
	raw, ok := fields[key]
	if !ok || len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, value) != nil {
		return false
	}
	for i := 1; i < len(raw)-1; i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if raw[i] != 'u' {
			continue
		}
		n, err := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		i += 4
		if n >= 0xdc00 && n <= 0xdfff {
			return false
		}
		if n >= 0xd800 && n <= 0xdbff {
			if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return false
			}
			low, err := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return true
}

func acpStringEquals(fields map[string]json.RawMessage, key, expected string) bool {
	var s string
	return acpString(fields, key, &s) && s == expected
}

func acpRequest(id, method string, params any) ([]byte, error) {
	frame := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	if id != "" {
		frame["id"] = id
	}
	return acpEncode(frame)
}

func acpEncode(frame any) ([]byte, error) {
	b, err := json.Marshal(frame)
	if err != nil || len(b)+1 > antigravityACPFrameLimit {
		return nil, errors.New("acp: encoded frame exceeds limit")
	}
	return append(b, '\n'), nil
}
