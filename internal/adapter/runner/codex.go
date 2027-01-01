package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
)

var codexSpec = &Spec{
	Name:         "codex",
	Provider:     "codex",
	DefaultCLI:   "codex",
	AccountEnv:   "CODEX_HOME",
	SettingNames: []string{"cli", "workdir", "model", "sandbox", "skip_git_repo_check", "writable_roots", "network_access", "extra_args", "env"},
	Prompt:       PromptStdin,
	MaxOutput:    8 << 20,
	Capabilities: Capabilities{ExactResume: true, Stoppable: true, StructuredErrors: true, TurnUsage: true, CumulativeTurnUsage: true, TellsTurnEnd: true},
	Argv:         func(set Settings, session, _ string) []string { return codexArgv(set, session) },
	Read: func(turn Status) Reading {
		o := ParseCodexEvents(turn.Stdout)
		if o.Evidence.Source != "" {
			o.Evidence.ExitCode = runnerEvidence(turn).ExitCode
		}
		return Reading{Session: o.ThreadID, Completed: o.Completed && !o.Failed && turn.ExitCode == 0, EndedNormally: !decide.Declined(o.Class), Class: o.Class, Unfamiliar: o.Unfamiliar, Evidence: o.Evidence, Usage: o.Usage, UnrecognizedShapes: append(o.UnrecognizedShapes, codexEndMissing(turn, o)...)}
	},
	Limits: &LimitLookup{
		UsageSource: "codex_rate_limits_read",
		Read: func(ctx context.Context, cli string, env []string) (Limits, error) {
			return ReadCodexLimits(ctx, cli, env)
		},
		EvidenceSource: "codex_rate_limits", EvidenceCode: "subscription_window_blocked",
		ProbeDetail: "account/rateLimits/read: ",
	},
	Probe: ProbeSpec{
		Command: func(p ProbeRequest) ([]string, string) {
			argv := []string{p.CLI, "exec", "--json", "--ephemeral", "--skip-git-repo-check", "-s", "read-only"}
			if p.Model != "" {
				argv = append(argv, "-m", p.Model)
			}
			return append(argv, p.Prompt), ""
		},
		Judge: func(stdout []byte, code int) ProbeVerdict {
			o := ParseCodexEvents(stdout)
			switch {
			case o.Completed && !o.Failed && code == 0:
				return ProbeVerdict{OK: true, Detail: "turn.completed"}
			case o.Failed:
				return ProbeVerdict{Class: o.Class, Detail: "turn.failed"}
			}
			return ProbeVerdict{Class: decide.ErrUnknown, Detail: fmt.Sprintf("exit %d without turn.completed", code)}
		},
	},
}

func NewCodex(cfg config.Codex, dir string) *Headless {
	h, _ := New(config.Agent{Adapter: codexSpec.Name, Codex: &cfg}, dir)
	return h
}

type CodexOutcome struct {
	Evidence           evidence.Detail
	ThreadID           string
	Completed          bool
	Failed             bool
	Class              decide.ErrorClass
	Unfamiliar         decide.UnfamiliarError
	Usage              *adapter.TurnUsage
	UnrecognizedShapes []adapter.UnrecognizedShape
}

func ParseCodexEvents(stdout []byte) CodexOutcome {
	out := CodexOutcome{Class: decide.ErrUnknown}
	var turnCodes []string
	seenShapes := make(map[adapter.UnrecognizedShape]struct{})
	add := func(s adapter.UnrecognizedShape) {
		if _, dup := seenShapes[s]; dup {
			return
		}
		seenShapes[s] = struct{}{}
		out.UnrecognizedShapes = append(out.UnrecognizedShapes, s)
	}
	addShape := func(kind, key string) {
		if key != "" {
			add(adapter.UnrecognizedShape{Source: "codex_events", Kind: kind, Key: key})
		}
	}
	sc := bufio.NewScanner(bytes.NewReader(stdout))
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		var e struct {
			Type     string `json:"type"`
			ThreadID string `json:"thread_id"`
			Error    *struct {
				Code   string `json:"code"`
				Type   string `json:"type"`
				Status *int   `json:"status"`
			} `json:"error"`
			Code   string          `json:"code"`
			Status *int            `json:"status"`
			Usage  json.RawMessage `json:"usage"`
		}
		err := json.Unmarshal(sc.Bytes(), &e)
		for _, s := range codexFormat(e.Type, sc.Bytes()) {
			add(s)
		}
		if err != nil {
			continue
		}
		switch e.Type {
		case "thread.started":
			out.ThreadID = e.ThreadID
		case "turn.started", "item.started", "item.updated", "item.completed":
		case "turn.completed":
			out.Completed, out.Failed = true, false
			out.Usage = codexUsage(e.Usage)
			out.Evidence = evidence.Clean(evidence.Detail{Source: "codex_events"})
		case "turn.failed", "error":
			out.Failed = true
			if e.Code != "" && adapter.ClassifyCode(e.Code) == decide.ErrUnknown {
				addShape("error_code", "code:"+e.Code)
			}
			codes, errorCode, errorType := []string{e.Code}, "", ""
			detail := evidence.Detail{Source: "codex_events", Code: e.Code, HTTPStatus: e.Status}
			if e.Error != nil {
				if e.Error.Code != "" && adapter.ClassifyCode(e.Error.Code) == decide.ErrUnknown {
					addShape("error_code", "code:"+e.Error.Code)
				}
				if e.Error.Type != "" && adapter.ClassifyCode(e.Error.Type) == decide.ErrUnknown {
					addShape("error_code", "type:"+e.Error.Type)
				}
				detail.Category, errorCode, errorType = e.Error.Type, e.Error.Code, e.Error.Type
				if e.Error.Status != nil {
					detail.HTTPStatus = e.Error.Status
				}
				if evidence.Code(detail.Code) == "unavailable" {
					detail.Code = e.Error.Code
				}
				detail.Code = decide.WidestRestrictionCode(detail.Code, e.Error.Code, e.Error.Type)
				codes = append(codes, e.Error.Code, e.Error.Type)
				if e.Error.Status != nil {
					codes = append(codes, fmt.Sprint(*e.Error.Status))
				}
			}
			if detail.HTTPStatus != nil && (e.Error == nil || e.Error.Status == nil) {
				codes = append(codes, fmt.Sprint(*detail.HTTPStatus))
			}
			turnCodes = append(turnCodes, codes...)
			if u := adapter.Unfamiliar(detail.HTTPStatus, errorType, e.Code, errorCode); u.Any() || len(turnCodes) == len(codes) {
				out.Unfamiliar = u
			}
			cleaned := evidence.Clean(detail)
			if out.Class == decide.ErrUnknown && (out.Evidence.Source == "" || hasStructuredEvidence(cleaned) || !hasStructuredEvidence(out.Evidence)) {
				out.Evidence = cleaned
			}
			if cl := adapter.Classify(codes...); cl != decide.ErrUnknown && (!decide.Declined(out.Class) || cl != out.Class && adapter.Prefer(out.Class, cl) == cl) {
				out.Class = cl
				out.Evidence = cleaned
			} else if cl == decide.ErrRestricted && decide.WiderRestriction(out.Evidence, cleaned) {
				out.Evidence = cleaned
			}
		default:
			if e.Type != "" {
				addShape("event_type", e.Type)
			}
		}
	}
	if out.Class == decide.ErrRateLimit && adapter.Classify(turnCodes...) == decide.ErrUnknown {
		out.Class = decide.ErrUnknown
	}
	return out
}

func hasStructuredEvidence(d evidence.Detail) bool {
	return d.Category != "unavailable" || d.Code != "unavailable" || d.HTTPStatus != nil
}

func codexUsage(raw json.RawMessage) *adapter.TurnUsage {
	var u map[string]json.RawMessage
	if json.Unmarshal(raw, &u) != nil {
		return nil
	}
	var out adapter.TurnUsage
	for key, dst := range map[string]**int64{
		"input_tokens":             &out.Input,
		"cached_input_tokens":      &out.CachedInput,
		"cache_write_input_tokens": &out.CacheWriteInput,
		"output_tokens":            &out.Output,
		"reasoning_output_tokens":  &out.ReasoningOutput,
	} {
		*dst = tokenCount(u[key])
	}
	if out.Input == nil && out.CachedInput == nil && out.CacheWriteInput == nil && out.Output == nil && out.ReasoningOutput == nil {
		return nil
	}
	return &out
}

const MaxTurnTokens = 10_000_000_000

func tokenCount(raw json.RawMessage) *int64 {
	if len(raw) == 0 || len(raw) > 11 {
		return nil
	}
	for _, c := range raw {
		if c < '0' || c > '9' {
			return nil
		}
	}
	if len(raw) > 1 && raw[0] == '0' {
		return nil
	}
	n, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil || n > MaxTurnTokens {
		return nil
	}
	return &n
}

func codexSettings(a config.Agent) (Settings, bool) {
	c := a.Codex
	if c == nil {
		return Settings{}, false
	}
	set := Settings{CLI: c.CLI, Workdir: c.Workdir, Model: c.Model, Env: c.Env, ExtraArgs: c.ExtraArgs, AddDirs: c.AddDirs, Options: map[string]string{}}
	if c.RouteEffort != "" {
		set.Options["effort"] = c.RouteEffort
	}
	if c.Sandbox != "" {
		set.Options["sandbox"] = c.Sandbox
	}
	if c.SkipGitRepoCheck {
		set.Options["skip_git_repo_check"] = "true"
	}
	if len(c.WritableRoots) > 0 {
		roots := make([]string, 0, len(c.WritableRoots))
		for _, d := range c.WritableRoots {
			roots = append(roots, strconv.Quote(d))
		}
		set.Options["writable_roots"] = "[" + strings.Join(roots, ",") + "]"
	}
	if c.NetworkAccess {
		set.Options["network_access"] = "true"
	}
	return set, true
}

func codexArgv(set Settings, session string) []string {
	args := []string{set.CLI, "exec"}
	if session != "" {
		args = append(args, "resume")
	}
	args = append(args, "--json")
	if set.Model != "" {
		args = append(args, "-m", set.Model)
	}
	if set.Options["skip_git_repo_check"] != "" {
		args = append(args, "--skip-git-repo-check")
	}
	if sandbox := set.Options["sandbox"]; sandbox != "" {
		if session != "" {
			args = append(args, "-c", fmt.Sprintf("sandbox_mode=%q", sandbox))
		} else {
			args = append(args, "-s", sandbox)
		}
	}
	if roots := set.Options["writable_roots"]; roots != "" {
		args = append(args, "-c", "sandbox_workspace_write.writable_roots="+roots)
	}
	if set.Options["network_access"] != "" {
		args = append(args, "-c", "sandbox_workspace_write.network_access=true")
	}
	if session == "" {
		for _, dir := range set.AddDirs {
			args = append(args, "--add-dir", dir)
		}
	}
	if effort := set.Options["effort"]; effort != "" {
		args = append(args, config.CodexEffortArgs(effort)...)
	}
	args = append(args, set.ExtraArgs...)
	if session != "" {
		args = append(args, session)
	}
	return append(args, "-")
}
