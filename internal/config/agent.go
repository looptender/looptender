package config

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/billing"
)

type Agent struct {
	Adapter     string       `yaml:"adapter"`
	Provider    string       `yaml:"provider,omitempty"`
	Group       string       `yaml:"group,omitempty"`
	Account     string       `yaml:"account,omitempty"`
	Billing     string       `yaml:"billing,omitempty"`
	BB          *BB          `yaml:"bb,omitempty"`
	Process     *Process     `yaml:"process,omitempty"`
	Claude      *Claude      `yaml:"claude,omitempty"`
	Codex       *Codex       `yaml:"codex,omitempty"`
	Cursor      *Cursor      `yaml:"cursor,omitempty"`
	Antigravity *Antigravity `yaml:"antigravity,omitempty"`
	ACP         *ACPConfig   `yaml:"acp,omitempty"`
	Sessionpipe *Sessionpipe `yaml:"sessionpipe,omitempty"`
	Custom      *Custom      `yaml:"custom,omitempty"`
}

type BB struct {
	Thread                 string      `yaml:"thread,omitempty"`
	NewThread              bool        `yaml:"new_thread,omitempty"`
	SwitchInPlace          bool        `yaml:"switch_in_place,omitempty"`
	Lanes                  string      `yaml:"lanes,omitempty"`
	LanesReturn            string      `yaml:"lanes_return,omitempty"`
	Project                string      `yaml:"project,omitempty"`
	Environment            string      `yaml:"environment,omitempty"`
	PermissionMode         string      `yaml:"permission_mode,omitempty"`
	MoveChildren           *bool       `yaml:"move_children,omitempty"`
	ReplaceBlockedChildren *bool       `yaml:"replace_blocked_children,omitempty"`
	ChildModel             string      `yaml:"child_model,omitempty"`
	ChildReasoning         string      `yaml:"child_reasoning,omitempty"`
	ChildPermissionMode    string      `yaml:"child_permission_mode,omitempty"`
	CLI                    string      `yaml:"cli,omitempty"`
	Model                  string      `yaml:"model,omitempty"`
	Reasoning              string      `yaml:"reasoning,omitempty"`
	RetrySignalTTL         Duration    `yaml:"retry_signal_ttl,omitempty"`
	Children               *BBChildren `yaml:"children,omitempty"`
}

type BBChildren struct {
	RetryErrored  bool `yaml:"retry_errored,omitempty"`
	MaxPerCheck   int  `yaml:"max_per_check,omitempty"`
	MaxPerEpisode int  `yaml:"max_per_episode,omitempty"`
	RecordModels  bool `yaml:"record_models,omitempty"`
}

const (
	DefaultLanesPerCheck   = 5
	DefaultLanesPerEpisode = 20
	MaxLanesPerCheck       = 20
	MaxLanesPerEpisode     = 100
)

func (b *BB) RecordLaneModels() bool {
	return b != nil && b.Children != nil && b.Children.RecordModels
}

func (b *BB) RetryErroredLanes() bool {
	return b != nil && b.Children != nil && b.Children.RetryErrored
}

func (b *BB) LanesPerCheck() int {
	if b == nil || b.Children == nil || b.Children.MaxPerCheck <= 0 {
		return DefaultLanesPerCheck
	}
	return b.Children.MaxPerCheck
}

func (b *BB) LanesPerEpisode() int {
	if b == nil || b.Children == nil || b.Children.MaxPerEpisode <= 0 {
		return DefaultLanesPerEpisode
	}
	return b.Children.MaxPerEpisode
}

const (
	LanesStay        = "stay"
	LanesSame        = "same"
	LanesNewProvider = "new-provider"
	LanesBack        = "back"
)

func validLanes(v string) bool { return v == "" || v == LanesStay || v == LanesSame }

func validLanesReturn(v, lanes string) bool {
	return v == "" || lanes == LanesSame && (v == LanesBack || v == LanesStay)
}

func (b *BB) MovesLanes() bool {
	return b != nil && b.SwitchInPlace && b.Model != "" && b.Lanes == LanesSame
}

func (b *BB) LanesComeBack() bool { return b.MovesLanes() && b.LanesReturn != LanesStay }

const DefaultNewThreadPermission = "accept-edits"

func (b BB) ReplacesChildren() bool {
	return b.NewThread && b.ChildrenFollow() && (b.ReplaceBlockedChildren == nil || *b.ReplaceBlockedChildren)
}

func (b BB) SuccessorModel() (model, reasoning string) {
	if b.ChildModel != "" {
		return b.ChildModel, b.ChildReasoning
	}
	return b.Model, b.Reasoning
}

func (b BB) SuccessorPermission() string {
	if b.ChildPermissionMode != "" {
		return b.ChildPermissionMode
	}
	return DefaultNewThreadPermission
}

func PermissionRank(mode string) int {
	switch mode {
	case "accept-edits":
		return 0
	case "auto":
		return 1
	case "full":
		return 2
	}
	return -1
}

func (b BB) ChildrenFollow() bool { return b.MoveChildren == nil || *b.MoveChildren }

func (b BB) NewThreadPermission() string {
	if b.PermissionMode == "" {
		return DefaultNewThreadPermission
	}
	return b.PermissionMode
}

type Process struct {
	StatusCommand []string          `yaml:"status_command"`
	ResumeCommand []string          `yaml:"resume_command"`
	StopCommand   []string          `yaml:"stop_command,omitempty"`
	ExitCodes     map[int]string    `yaml:"exit_codes,omitempty"`
	Env           map[string]string `yaml:"env,omitempty"`
	Timeout       Duration          `yaml:"timeout,omitempty"`
	TurnEndPoll   *Duration         `yaml:"turn_end_poll,omitempty"`
}

const (
	DefaultTurnEndPoll = 30 * time.Second
	MinTurnEndPoll     = 15 * time.Second
)

func (p Process) TurnEndPollEvery() time.Duration {
	if p.TurnEndPoll == nil {
		return DefaultTurnEndPoll
	}
	return p.TurnEndPoll.Duration
}

type Claude struct {
	CLI            string            `yaml:"cli,omitempty"`
	Workdir        string            `yaml:"workdir"`
	Model          string            `yaml:"model,omitempty"`
	Effort         string            `yaml:"effort,omitempty"`
	PermissionMode string            `yaml:"permission_mode,omitempty"`
	MaxBudgetUSD   float64           `yaml:"max_budget_usd,omitempty"`
	ExtraArgs      []string          `yaml:"extra_args,omitempty"`
	Env            map[string]string `yaml:"env,omitempty"`
}

type Codex struct {
	CLI              string            `yaml:"cli,omitempty"`
	Workdir          string            `yaml:"workdir"`
	Model            string            `yaml:"model,omitempty"`
	Sandbox          string            `yaml:"sandbox,omitempty"`
	SkipGitRepoCheck bool              `yaml:"skip_git_repo_check,omitempty"`
	WritableRoots    []string          `yaml:"writable_roots,omitempty"`
	NetworkAccess    bool              `yaml:"network_access,omitempty"`
	ExtraArgs        []string          `yaml:"extra_args,omitempty"`
	Env              map[string]string `yaml:"env,omitempty"`
	AddDirs          []string          `yaml:"-"`
	RouteEffort      string            `yaml:"-"`
}

type Cursor struct {
	CLI                string            `yaml:"cli,omitempty"`
	Workdir            string            `yaml:"workdir"`
	Model              string            `yaml:"model,omitempty"`
	Env                map[string]string `yaml:"env,omitempty"`
	FreshStartVersions []string          `yaml:"fresh_start_versions,omitempty"`
	Transport          string            `yaml:"transport,omitempty"`
	Authenticate       bool              `yaml:"authenticate,omitempty"`
}

const CursorTransportACP = "acp"

func (c *Cursor) ACP() bool { return c != nil && c.Transport == CursorTransportACP }

var CursorVersionPattern = regexp.MustCompile(`^[0-9]{4}\.[0-9]{2}\.[0-9]{2}-[0-9a-f]{7,40}$`)

var grokVersionLinePattern = regexp.MustCompile(`^(grok [0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6} \([0-9a-f]{7,40}\))(?: \[[a-z]{1,16}\])?$`)

var grokTurnVersionPattern = regexp.MustCompile(`^grok [0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6} \([0-9a-f]{7,40}\)$`)

func ValidCursorTurnVersion(v string) bool {
	return CursorVersionPattern.MatchString(v) || grokTurnVersionPattern.MatchString(v)
}

func CursorTurnVersion(answer string) string {
	if CursorVersionPattern.MatchString(answer) {
		return answer
	}
	if m := grokVersionLinePattern.FindStringSubmatch(answer); m != nil {
		return m[1]
	}
	return ""
}

type Antigravity struct {
	CLI     string            `yaml:"cli,omitempty"`
	Workdir string            `yaml:"workdir"`
	Agent   string            `yaml:"agent,omitempty"`
	Mode    string            `yaml:"mode,omitempty"`
	Sandbox bool              `yaml:"sandbox,omitempty"`
	AddDirs []string          `yaml:"add_dir,omitempty"`
	Env     map[string]string `yaml:"env,omitempty"`
	Model   string            `yaml:"model,omitempty"`
	Effort  string            `yaml:"effort,omitempty"`
}

type ACPConfig struct {
	Command []string          `yaml:"command"`
	Workdir string            `yaml:"workdir"`
	Env     map[string]string `yaml:"env,omitempty"`
	Model   string            `yaml:"model,omitempty"`
	Effort  string            `yaml:"effort,omitempty"`
}

func ValidACPOption(v string) bool {
	if v == "" || len(v) > 128 || !utf8.ValidString(v) || strings.TrimSpace(v) != v {
		return false
	}
	return strings.IndexFunc(v, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) < 0
}

type Sessionpipe struct {
	Session         string   `yaml:"session"`
	EventsFile      string   `yaml:"events_file"`
	LimitsFile      string   `yaml:"limits_file,omitempty"`
	StaleAfter      Duration `yaml:"stale_after,omitempty"`
	ClosedHoldAfter Duration `yaml:"closed_hold_after,omitempty"`
	CLI             string   `yaml:"cli,omitempty"`
	Send            string   `yaml:"send,omitempty"`
	Children        string   `yaml:"children,omitempty"`
}

const SessionpipeSendWakeOnly = "wake_only"

const SessionpipeChildrenObserved = "observed"

func (a Agent) WakesObserved() bool {
	return a.Sessionpipe != nil && a.Sessionpipe.Send == SessionpipeSendWakeOnly
}

const SessionpipeAdapter = "sessionpipe"

const DefaultSessionpipeStaleAfter = 10 * time.Minute

const DefaultSessionpipeClosedHoldAfter = 24 * time.Hour

var sessionpipeRefRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}:[A-Za-z0-9._:-]{1,128}$`)

func SplitSessionpipeRef(s string) (harness, id string, ok bool) {
	if !sessionpipeRefRE.MatchString(s) {
		return "", "", false
	}
	harness, id, _ = strings.Cut(s, ":")
	return harness, id, true
}

func ObservedOnly(adapter string) bool { return adapter == SessionpipeAdapter }

func (a Agent) ClosedChatHoldAfter() time.Duration {
	if !ObservedOnly(a.Adapter) || a.Sessionpipe == nil {
		return 0
	}
	if d := a.Sessionpipe.ClosedHoldAfter.Duration; d > 0 {
		return d
	}
	return DefaultSessionpipeClosedHoldAfter
}

func (l Loop) SendsNothing() bool { return ObservedOnly(l.Adapter) && !l.Agent.WakesObserved() }

func (l Loop) Unbounded() bool { return len(l.Limits.Configured()) == 0 && !l.SendsNothing() }

var Adapters = []string{"bb", "process", "claude", "codex", "cursor", "antigravity", "acp", SessionpipeAdapter, CustomAdapter}

func (a *Agent) applyDefaults() {
	if a.Cursor != nil && a.Cursor.CLI == "" {
		a.Cursor.CLI = "agent"
		if a.Cursor.ACP() {
			a.Cursor.CLI = "grok"
		}
	}
	if a.Antigravity != nil && a.Antigravity.CLI == "" {
		a.Antigravity.CLI = "agy"
	}
	if a.Sessionpipe != nil {
		if a.Sessionpipe.CLI == "" {
			a.Sessionpipe.CLI = "sessionpipe"
		}
		if a.Sessionpipe.StaleAfter.Duration == 0 {
			a.Sessionpipe.StaleAfter.Duration = DefaultSessionpipeStaleAfter
		}
		if a.Sessionpipe.ClosedHoldAfter.Duration == 0 {
			a.Sessionpipe.ClosedHoldAfter.Duration = DefaultSessionpipeClosedHoldAfter
		}
	}
	if a.Provider == "" {
		switch a.Adapter {
		case "claude":
			a.Provider = "claude-code"
		case "codex":
			a.Provider = "codex"
		case "cursor":
			a.Provider = "cursor"
		case "antigravity":
			a.Provider = "antigravity"
		case "acp":
			a.Provider = "acp"
		case SessionpipeAdapter:
			a.Provider = SessionpipeAdapter
		case CustomAdapter:
			if a.Custom != nil {
				a.Provider = a.Custom.Name
			}
		}
	}
	if a.Group == "" {
		a.Group = a.Provider
	}
	if a.Custom != nil {
		a.Custom.applyDefaults()
	}
	if a.BB != nil && a.BB.CLI == "" {
		a.BB.CLI = DefaultBBCLI
	}
	if a.Process != nil && a.Process.Timeout.Duration == 0 {
		a.Process.Timeout.Duration = DefaultProcessTimeout
	}
	if a.Claude != nil && a.Claude.CLI == "" {
		a.Claude.CLI = "claude"
	}
	if a.Codex != nil && a.Codex.CLI == "" {
		a.Codex.CLI = "codex"
	}
}

var accountIDRE = regexp.MustCompile(`^[0-9a-f]{32}$`)

func ValidAccountID(s string) bool { return accountIDRE.MatchString(s) }

func (a Agent) validate(where string) []error {
	var errs []error
	add := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(where+format, args...))
	}
	set := map[string]bool{"bb": a.BB != nil, "process": a.Process != nil, "claude": a.Claude != nil, "codex": a.Codex != nil, "cursor": a.Cursor != nil, "antigravity": a.Antigravity != nil, "acp": a.ACP != nil, SessionpipeAdapter: a.Sessionpipe != nil, CustomAdapter: a.Custom != nil}
	known := false
	for _, n := range Adapters {
		if a.Adapter == n {
			known = true
		}
	}
	if !known {
		add("adapter must be one of %s", strings.Join(Adapters, ", "))
		return errs
	}
	if a.Account != "" && !ValidAccountID(a.Account) {
		add("account must be an accounts catalog ID: the 32 lowercase hexadecimal characters accounts add prints")
	}
	if !set[a.Adapter] {
		add("%s is required for the %s adapter", a.Adapter, a.Adapter)
	}
	a.validateBilling(add)
	for name, on := range set {
		if on && name != a.Adapter {
			add("%s is set but the adapter is %s", name, a.Adapter)
		}
	}
	switch {
	case a.Adapter == "bb" && a.BB != nil:
		switch {
		case a.BB.NewThread && a.BB.Thread != "":
			add("bb.thread and bb.new_thread cannot both be set")
		case a.BB.NewThread && a.Provider == "":
			add("bb.new_thread needs provider: the new thread is created on that BB provider")
		case !a.BB.NewThread && a.BB.Thread == "":
			add("bb.thread is required (or bb.new_thread for a fallback that starts a new thread at handoff)")
		case !a.BB.NewThread && (a.BB.Project != "" || a.BB.Environment != "" || a.BB.PermissionMode != "" || a.BB.MoveChildren != nil || a.BB.ReplaceBlockedChildren != nil || a.BB.ChildModel != "" || a.BB.ChildReasoning != "" || a.BB.ChildPermissionMode != ""):
			add("bb.project, bb.environment, bb.permission_mode, bb.move_children, bb.replace_blocked_children and bb.child_* apply only with bb.new_thread")
		case a.BB.NewThread && a.BB.PermissionMode != "" && a.BB.PermissionMode != "accept-edits" && a.BB.PermissionMode != "auto" && a.BB.PermissionMode != "full":
			add("bb.permission_mode must be accept-edits, auto or full")
		}
		switch {
		case a.BB.SwitchInPlace && a.BB.NewThread:
			add("bb.switch_in_place and bb.new_thread cannot both be set: a switch in place changes the model of an existing thread and creates no conversation")
		case a.BB.SwitchInPlace && a.BB.Model == "" && a.BB.Reasoning == "":
			add("bb.switch_in_place needs bb.model or bb.reasoning: a switch in place changes only those")
		}
		switch {
		case !validLanes(a.BB.Lanes):
			add("bb.lanes must be %s or %s", LanesStay, LanesSame)
		case a.BB.Lanes != "" && !a.BB.SwitchInPlace:
			add("bb.lanes needs bb.switch_in_place: it says what lanes do at a step that changes the model in the same conversation")
		case a.BB.Lanes == LanesSame && a.BB.Model == "":
			add("bb.lanes: %s needs bb.model: a lane that stopped at a usage limit moves to that model", LanesSame)
		}
		if !validLanesReturn(a.BB.LanesReturn, a.BB.Lanes) {
			add("bb.lanes_return must be %s or %s, and needs bb.lanes: %s: it says whether a lane moved to this step goes back when the limit has passed", LanesBack, LanesStay, LanesSame)
		}
		if a.BB.ChildReasoning != "" && a.BB.ChildModel == "" {
			add("bb.child_reasoning needs bb.child_model")
		}
		if m := a.BB.ChildPermissionMode; m != "" && PermissionRank(m) < 0 {
			add("bb.child_permission_mode must be accept-edits, auto or full")
		}
		if d := a.BB.RetrySignalTTL.Duration; d != 0 && d < time.Minute {
			add("bb.retry_signal_ttl must be at least 1m")
		}
		if c := a.BB.Children; c != nil {
			if c.MaxPerCheck < 0 || c.MaxPerCheck > MaxLanesPerCheck {
				add("bb.children.max_per_check must be between 0 and %d (zero means %d)", MaxLanesPerCheck, DefaultLanesPerCheck)
			}
			if c.MaxPerEpisode < 0 || c.MaxPerEpisode > MaxLanesPerEpisode {
				add("bb.children.max_per_episode must be between 0 and %d (zero means %d)", MaxLanesPerEpisode, DefaultLanesPerEpisode)
			}
		}
	case a.Adapter == "process" && a.Process != nil:
		if len(a.Process.StatusCommand) == 0 {
			add("process.status_command is required")
		}
		if len(a.Process.ResumeCommand) == 0 {
			add("process.resume_command is required")
		}
		if every := a.Process.TurnEndPollEvery(); every != 0 && every < MinTurnEndPoll {
			add("process.turn_end_poll must be 0s (off) or at least %s", MinTurnEndPoll)
		}
		for code, class := range a.Process.ExitCodes {
			if !ValidErrorClass(class) {
				add("process.exit_codes[%d]: unknown error class %q", code, class)
			}
		}
	case a.Adapter == "cursor" && a.Cursor != nil:
		if a.Cursor.Workdir == "" {
			add("cursor.workdir is required")
		}
		switch a.Cursor.Transport {
		case "", "print", CursorTransportACP:
		default:
			add("cursor.transport must be print or acp")
		}
		if home, ok := a.Cursor.Env["GROK_HOME"]; ok && !strings.HasPrefix(home, "~/") && !filepath.IsAbs(home) {
			add("cursor.env.GROK_HOME must be an absolute path (a leading ~/ is expanded)")
		}
		if a.Cursor.Authenticate && !a.Cursor.ACP() {
			add("cursor.authenticate applies to the acp transport only")
		}
		if a.Cursor.ACP() && len(a.Cursor.FreshStartVersions) > 0 {
			add("cursor.fresh_start_versions applies to the print transport only")
		}
		if len(a.Cursor.FreshStartVersions) > 16 {
			add("cursor.fresh_start_versions: at most 16 versions")
		}
		for _, v := range a.Cursor.FreshStartVersions {
			if !ValidCursorTurnVersion(v) {
				add("cursor.fresh_start_versions: each entry must be a Grok Build (formerly Cursor) CLI version such as 2030.01.02-abcdef0 or grok 1.2.3 (0123456789ab)")
				break
			}
		}
	case a.Adapter == "antigravity" && a.Antigravity != nil:
		if a.Antigravity.Workdir == "" {
			add("antigravity.workdir is required")
		}
		if len(a.Antigravity.AddDirs) > 16 {
			add("antigravity.add_dir: at most 16 directories")
		}
		for _, d := range a.Antigravity.AddDirs {
			if strings.TrimSpace(d) == "" {
				add("antigravity.add_dir: entries must be non-empty")
				break
			}
		}
		if m := a.Antigravity.Model; m != "" {
			switch {
			case !ValidAntigravityOption(m):
				add("antigravity.model must be an Antigravity model option such as gemini-4-carbon")
			case AntigravityOpusModel(m):
				add("antigravity.model %q: %s", m, AntigravityOpusRefusal)
			}
		}
		if mode := a.Antigravity.Mode; mode != "" && !ValidAntigravityMode(mode) {
			add(AntigravityModeError)
		}
		if e := a.Antigravity.Effort; e != "" && !ValidAntigravityOption(e) {
			add("antigravity.effort must be an Antigravity thinking level such as medium")
		}
	case a.Adapter == "acp" && a.ACP != nil:
		if len(a.ACP.Command) == 0 {
			add("acp.command is required: a non-empty argv list starting with the executable name or path")
		} else {
			if strings.TrimSpace(a.ACP.Command[0]) == "" {
				add("acp.command[0] must be a non-empty executable name or path")
			}
			for i, arg := range a.ACP.Command {
				if arg == "" {
					if i > 0 {
						add("acp.command[%d] must be non-empty", i)
					}
					break
				}
				if !utf8.ValidString(arg) || strings.IndexFunc(arg, unicode.IsControl) >= 0 {
					add("acp.command[%d] must be valid UTF-8 with no control characters", i)
					break
				}
			}
		}
		if strings.TrimSpace(a.ACP.Workdir) == "" {
			add("acp.workdir is required")
		} else if !utf8.ValidString(a.ACP.Workdir) || strings.IndexFunc(a.ACP.Workdir, unicode.IsControl) >= 0 {
			add("acp.workdir must be valid UTF-8 with no control characters")
		}
		for k, v := range a.ACP.Env {
			if strings.TrimSpace(k) == "" || strings.Contains(k, "=") || !utf8.ValidString(k) || strings.IndexFunc(k, unicode.IsControl) >= 0 {
				add("acp.env: invalid environment variable name %q", k)
				break
			}
			if !utf8.ValidString(v) || strings.IndexFunc(v, unicode.IsControl) >= 0 {
				add("acp.env[%q] must be valid UTF-8 with no control characters", k)
				break
			}
		}
		if a.ACP.Model != "" && !ValidACPOption(a.ACP.Model) {
			add("acp.model must be one value the agent offers for its model option: at most 128 bytes with no spaces or control characters")
		}
		if a.ACP.Effort != "" && !ValidACPOption(a.ACP.Effort) {
			add("acp.effort must be one value the agent offers for its thought level option: at most 128 bytes with no spaces or control characters")
		}
	case a.Adapter == SessionpipeAdapter && a.Sessionpipe != nil:
		if _, _, ok := SplitSessionpipeRef(a.Sessionpipe.Session); !ok {
			add("sessionpipe.session must be <harness>:<id> as sessionpipe names the session, for example claude-code:8c132906-8c3f-4814-870a-afc3d05e1d2e")
		}
		if strings.TrimSpace(a.Sessionpipe.EventsFile) == "" {
			add("sessionpipe.events_file is required: the file given to `sessionpipe sink add file:PATH --tier 0`")
		}
		if d := a.Sessionpipe.StaleAfter.Duration; d != 0 && (d < 2*time.Minute || d > 7*24*time.Hour) {
			add("sessionpipe.stale_after must be between 2m and 168h")
		}
		if d := a.Sessionpipe.ClosedHoldAfter.Duration; d != 0 && (d < time.Hour || d > 30*24*time.Hour) {
			add("sessionpipe.closed_hold_after must be between 1h and 720h")
		}
		if l := a.Sessionpipe.LimitsFile; l != "" {
			if strings.TrimSpace(l) == "" {
				add("sessionpipe.limits_file must be a path or absent: the file given to `sessionpipe sink add file:PATH --tier 1`")
			} else if filepath.Clean(l) == filepath.Clean(a.Sessionpipe.EventsFile) {
				add("sessionpipe.limits_file must be a different file from sessionpipe.events_file: the tier-1 sink is kept separate from the tier-0 sink")
			}
		}
		if s := a.Sessionpipe.Send; s != "" && s != SessionpipeSendWakeOnly {
			add("sessionpipe.send must be %s or absent (absent never sends)", SessionpipeSendWakeOnly)
		}
		if s := a.Sessionpipe.Children; s != "" && s != SessionpipeChildrenObserved {
			add("sessionpipe.children must be %s or absent (absent reads no other session)", SessionpipeChildrenObserved)
		}
	case a.Adapter == "claude" && a.Claude != nil:
		if a.Claude.Workdir == "" {
			add("claude.workdir is required")
		}
	case a.Adapter == "codex" && a.Codex != nil:
		if a.Codex.Workdir == "" {
			add("codex.workdir is required")
		}
		a.Codex.validateWorkspaceWrite(add)
	case a.Adapter == CustomAdapter && a.Custom != nil:
		a.Custom.validate(add)
	}
	return errs
}

const (
	CodexWorkspaceWrite   = "workspace-write"
	MaxCodexWritableRoots = 16
)

func (c *Codex) validateWorkspaceWrite(add func(string, ...any)) {
	if (len(c.WritableRoots) > 0 || c.NetworkAccess) && c.Sandbox != CodexWorkspaceWrite {
		add("codex.writable_roots and codex.network_access need codex.sandbox: %s", CodexWorkspaceWrite)
	}
	if len(c.WritableRoots) > MaxCodexWritableRoots {
		add("codex.writable_roots: at most %d directories", MaxCodexWritableRoots)
	}
	for _, d := range c.WritableRoots {
		if problem := CodexWritableRootProblem(d); problem != "" {
			add("codex.writable_roots: %q %s", d, problem)
			break
		}
	}
}

func CodexWritableRootProblem(d string) string {
	switch {
	case !filepath.IsAbs(d):
		return "must be an absolute path"
	case filepath.Clean(d) != d:
		return "must be a clean path"
	case filepath.Dir(d) == d:
		return "cannot be the file system root"
	case !utf8.ValidString(d):
		return "must be valid UTF-8"
	}
	for _, r := range d {
		if unicode.IsControl(r) {
			return "cannot carry control characters"
		}
	}
	return ""
}

func (a Agent) BillingBasis() billing.Basis { return billing.Of(a.Billing) }

const KeyShapedEnvRefusal = "holds a key, and env is a Looptender file, which never holds a key; keep the key in the agent program's own store or a keychain helper in the route's account directory (docs/api-routes.md)"

func (a Agent) validateBilling(add func(string, ...any)) {
	if !billing.Valid(a.Billing) {
		add("billing must be subscription, metered or local")
		return
	}
	if !a.BillingBasis().API() {
		return
	}
	if a.Adapter != "claude" || a.Claude == nil {
		add("billing %s applies only to a headless Claude Code route (adapter claude) in this version; other agents stay on subscription", a.Billing)
		return
	}
	if strings.TrimSpace(a.Claude.Env["CLAUDE_CONFIG_DIR"]) == "" {
		add("billing %s needs the route's own account directory (claude.env.CLAUDE_CONFIG_DIR): the default Claude Code login is never an API route", a.Billing)
	}
}

func (a Agent) Model() string {
	switch {
	case a.BB != nil:
		return a.BB.Model
	case a.Cursor != nil:
		return a.Cursor.Model
	case a.Claude != nil:
		return a.Claude.Model
	case a.Codex != nil:
		return a.Codex.Model
	case a.Custom != nil:
		return a.Custom.Values["model"]
	case a.Antigravity != nil:
		return a.Antigravity.Model
	case a.ACP != nil:
		return a.ACP.Model
	}
	return ""
}

func (a Agent) Describe() string {
	s := a.Adapter
	switch {
	case a.BB != nil && a.BB.NewThread:
		s += " new thread"
	case a.BB != nil:
		s += " " + a.BB.Thread
	case a.Cursor != nil:
		s += " " + a.Cursor.Workdir
	case a.Antigravity != nil:
		s += " " + a.Antigravity.Workdir
		if a.Antigravity.Mode != "" {
			s += " (" + a.Antigravity.ModeDescription() + ")"
		}
	case a.ACP != nil:
		s += " " + a.ACP.Workdir
	case a.Sessionpipe != nil:
		s += " " + a.Sessionpipe.Session + " (observed)"
	case a.Claude != nil:
		s += " " + a.Claude.Workdir
	case a.Codex != nil:
		s += " " + a.Codex.Workdir
	case a.Custom != nil:
		s += " " + a.Custom.Name + " " + a.Custom.Workdir
	}
	if m := a.Model(); m != "" {
		s += " (" + m + ")"
	}
	return s
}

func (a *Agent) resolvePaths(base string) {
	if a.Custom != nil {
		a.Custom.resolvePaths(base)
	}
	if a.Cursor != nil {
		a.Cursor.Workdir = resolve(base, a.Cursor.Workdir)
		a.Cursor.CLI = resolveExec(base, a.Cursor.CLI)
		if home, ok := a.Cursor.Env["GROK_HOME"]; ok && strings.HasPrefix(home, "~/") {
			env := make(map[string]string, len(a.Cursor.Env))
			for k, v := range a.Cursor.Env {
				env[k] = v
			}
			env["GROK_HOME"] = resolve(base, home)
			a.Cursor.Env = env
		}
	}
	if a.Antigravity != nil {
		a.Antigravity.Workdir = resolve(base, a.Antigravity.Workdir)
		a.Antigravity.CLI = resolveExec(base, a.Antigravity.CLI)
		for i, d := range a.Antigravity.AddDirs {
			a.Antigravity.AddDirs[i] = resolve(base, d)
		}
	}
	if a.ACP != nil {
		a.ACP.Workdir = resolve(base, a.ACP.Workdir)
		resolveArgv(base, a.ACP.Command)
	}
	if a.Sessionpipe != nil {
		a.Sessionpipe.EventsFile = resolve(base, a.Sessionpipe.EventsFile)
		if strings.TrimSpace(a.Sessionpipe.LimitsFile) != "" {
			a.Sessionpipe.LimitsFile = resolve(base, a.Sessionpipe.LimitsFile)
		}
		a.Sessionpipe.CLI = resolveExec(base, a.Sessionpipe.CLI)
	}
	if a.BB != nil {
		a.BB.CLI = resolveExec(base, a.BB.CLI)
	}
	if a.Process != nil {
		resolveArgv(base, a.Process.StatusCommand)
		resolveArgv(base, a.Process.ResumeCommand)
		resolveArgv(base, a.Process.StopCommand)
	}
	if a.Claude != nil {
		a.Claude.Workdir = resolve(base, a.Claude.Workdir)
		a.Claude.CLI = resolveExec(base, a.Claude.CLI)
	}
	if a.Codex != nil {
		a.Codex.Workdir = resolve(base, a.Codex.Workdir)
		a.Codex.CLI = resolveExec(base, a.Codex.CLI)
	}
}

func (a Agent) RouteLabels() []string {
	out := []string{a.Provider, a.Group}
	if a.BB != nil {
		out = append(out, a.BB.Model, a.BB.Reasoning)
	}
	return out
}

func (c *Config) RouteLabels() []string {
	out := c.Loop.Agent.RouteLabels()
	if c.FallbackSet != nil {
		for _, cand := range c.FallbackSet.Candidates {
			out = append(out, cand.ID)
			out = append(out, cand.Agent.RouteLabels()...)
		}
	}
	return out
}
