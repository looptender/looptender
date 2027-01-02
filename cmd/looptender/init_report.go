package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/goaltext"
)

const initTaskLimit = 1 << 20

const initCursorNotice = "Grok Build (formerly Cursor) starts a separate CLI conversation; existing IDE chats are not attached. Interactive permission bridging, quota/reset detection and fallback recovery are unavailable in print mode; --grok-transport acp holds for permission requests and can have fallbacks. Existing permissions are inherited. Doctor can check the stored login; models, quota and permissions stay unverified. One CLI version has been inspected and walked through live once on macOS; other versions and platforms are unverified."

const initTaskBindingNotice = "Task binding: snapshot imported into prompt.md at creation. Later edits to the original task source are not tracked; supervision rereads the saved prompt.md when preparing task prompts."

func readInitTask(ctx context.Context, input io.Reader) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	type result struct {
		data []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		data, err := io.ReadAll(io.LimitReader(input, initTaskLimit+1))
		done <- result{data, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case r := <-done:
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if r.err != nil {
			return "", errors.New("could not read task from stdin")
		}
		if len(r.data) > initTaskLimit {
			return "", errors.New("stdin task exceeds 1 MiB")
		}
		if !utf8.Valid(r.data) {
			return "", errors.New("stdin task must be UTF-8 text")
		}
		return string(r.data), nil
	}
}

type initReport struct {
	Memory                 initMemoryReport        `json:"memory"`
	SchemaVersion          int                     `json:"schemaVersion"`
	Version                string                  `json:"version"`
	Outcome                string                  `json:"outcome"`
	StartJSON              bool                    `json:"startJson"`
	Loop                   string                  `json:"loop"`
	DisplayName            string                  `json:"displayName,omitempty"`
	Project                string                  `json:"project"`
	Repositories           []initRepository        `json:"repositories"`
	RepositoriesNotCarried string                  `json:"repositoriesNotCarried,omitempty"`
	ConfigPath             string                  `json:"configPath"`
	StateDir               string                  `json:"stateDir"`
	PromptPath             string                  `json:"promptPath"`
	TaskPath               string                  `json:"taskPath,omitempty"`
	Goal                   *initGoalReport         `json:"goal,omitempty"`
	TaskSource             string                  `json:"taskSource"`
	TaskBinding            string                  `json:"taskBinding"`
	Primary                initTarget              `json:"primary"`
	Routes                 string                  `json:"routes"`
	Fallbacks              []initFallbackRef       `json:"fallbacks"`
	Limits                 initLimits              `json:"limits"`
	IdleSpacing            initIdleSpacing         `json:"idleSpacing"`
	Probes                 *initProbePolicy        `json:"probes,omitempty"`
	Next                   initNextCommands        `json:"next"`
	Limitations            []string                `json:"limitations"`
	NewThreadOffer         *newThreadOffer         `json:"newThreadOffer,omitempty"`
	DecisionsRecord        *initDecisionsReport    `json:"decisionsRecord,omitempty"`
	MemoryDir              *initMemoryDirReport    `json:"memoryDir,omitempty"`
	ModelPolicy            *initModelPolicyReport  `json:"modelPolicy,omitempty"`
	RouteProfile           *initRouteProfileReport `json:"routeProfile,omitempty"`
	Role                   string                  `json:"role"`
	CoordinatorProfile     *initCoordinatorProfile `json:"coordinatorProfile,omitempty"`
	WorkingAgreement       string                  `json:"workingAgreement,omitempty"`
	MenuLogin              *initMenuLoginReport    `json:"menuLogin,omitempty"`
	WorkingAgreementPreset string                  `json:"workingAgreementPreset,omitempty"`
	WorkingAgreementReason string                  `json:"workingAgreementReason,omitempty"`
	AgentPermissions       *initAgentPermissions   `json:"agentPermissions,omitempty"`
	ContextImport          *initImportReport       `json:"contextImport,omitempty"`
	Report                 string                  `json:"report"`
}

type initModelPolicyReport struct {
	Label    string `json:"label,omitempty"`
	Revision string `json:"revision"`
	Source   string `json:"source"`
	From     string `json:"from,omitempty"`
}

type initTarget struct {
	Agent          agentRef `json:"agent"`
	Account        string   `json:"account"`
	CatalogAccount string   `json:"catalogAccount,omitempty"`
}
type initFallbackRef struct {
	ID        string         `json:"id"`
	Target    initTarget     `json:"target"`
	NewThread *initNewThread `json:"newThread,omitempty"`
}

type initNewThread struct {
	Provider       string `json:"provider"`
	Model          string `json:"model"`
	Reasoning      string `json:"reasoning,omitempty"`
	Permission     string `json:"permission"`
	ChildrenFollow bool   `json:"childrenFollow"`
	Successors     bool   `json:"successors"`
	Text           string `json:"text"`
	Readiness      string `json:"readiness"`
}
type initLimits struct {
	NoProgressTimeout string   `json:"noProgressTimeout,omitempty"`
	LaneProgress      bool     `json:"laneProgress"`
	MaxSends          int64    `json:"maxSends,omitempty"`
	WakeEvery         string   `json:"wakeEvery"`
	StallAfter        string   `json:"stallAfter"`
	Interval          string   `json:"interval"`
	Backoff           string   `json:"backoff"`
	MaxNudges         int      `json:"maxNudges"`
	MaxReprompts      int      `json:"maxReprompts"`
	FailoverOn        []string `json:"failoverOn"`
	Deadline          string   `json:"deadline,omitempty"`
}
type initProbePolicy struct {
	Every                string `json:"every"`
	TTL                  string `json:"ttl"`
	DailyCapPerCandidate int    `json:"dailyCapPerCandidate"`
	ExactOutsideCap      bool   `json:"exactOutsideCap"`
	ManualOutsideCap     bool   `json:"manualOutsideCap"`
}
type initNextCommands struct {
	Doctor          []string `json:"doctor"`
	StartForeground []string `json:"startForeground"`
	StartBackground []string `json:"startBackground"`
	Service         []string `json:"service,omitempty"`
}

func initTargetOf(a config.Agent) initTarget {
	t := initTarget{Agent: refOf(a), Account: "inherited", CatalogAccount: a.Account}
	if (a.Claude != nil && len(a.Claude.Env) > 0) || (a.Codex != nil && len(a.Codex.Env) > 0) {
		t.Account = "explicit_directory"
	}
	return t
}

func printInitJSON(e env, o initOptions, cfg *config.Config, goal *control.Goal) int {
	cfgPath := filepath.Join(o.directory, config.FileName)
	r := initReport{
		Memory:        memoryInitReport(o, runtime.GOOS),
		SchemaVersion: 1, Version: version, Outcome: "created", StartJSON: true, Loop: o.name, DisplayName: o.displayName,
		Project: o.project, Repositories: o.repositories, RepositoriesNotCarried: o.repositoriesNotCarried, ConfigPath: cfgPath, StateDir: cfg.Loop.StateDir,
		PromptPath: filepath.Join(o.directory, "prompt.md"), TaskSource: "inline", TaskBinding: "snapshot",
		Primary: initTargetOf(cfg.Loop.Agent), Fallbacks: []initFallbackRef{},
		IdleSpacing: o.idleSpacing,
		Limits:      initLimits{MaxSends: o.maxSends, WakeEvery: o.wake.String(), StallAfter: o.stall.String(), Interval: o.interval.String(), Backoff: o.backoff.String(), MaxNudges: o.nudges, MaxReprompts: o.reprompts, FailoverOn: []string{}, Deadline: o.deadline},
		Next: initNextCommands{
			Doctor:          []string{keepgoingExecutable(), "doctor", "--json", "-c", cfgPath},
			StartForeground: []string{keepgoingExecutable(), "start", "--foreground", "-c", cfgPath},
			StartBackground: []string{keepgoingExecutable(), "start", "--background", "-c", cfgPath},
			Service:         serviceInstallCommand(cfgPath),
		},
		Limitations: []string{
			initBindingNotice(o),
			"Setup leaves supervision disabled; no agents, probes, logins, or schedulers are started.",
			"Target identity, account access, quota independence, and provider health have not been verified.",
			"Existing provider permissions are inherited; setup does not change models or logins on BB threads.",
			"Review the task, target, and configuration before explicitly starting supervision. Other timers are not detected or changed.",
		},
	}
	if !o.dryRun {
		r.MenuLogin = initMenuLoginJSON()
	}
	if o.memory != nil {
		r.Limitations[1] = "This invocation does not enable or start supervision; current destination state is not a continuing guarantee."
	}
	if o.memory != nil {
		r.Limitations = append(r.Limitations, initMemoryPeriodicNotice)
	}
	if o.succeeds != "" {
		r.Limitations = append(r.Limitations, successionFreshText)
	}
	r.Limitations = append(r.Limitations, initHeadlessNotices(o, cfg.Loop.Agent)...)
	if notice := initBBCompletionNotice(e.ctx, cfg.Loop.Agent, cfg.Loop.StateDir, o.nonInteractive); notice != "" {
		r.Limitations = append(r.Limitations, notice)
	}
	if o.agent == "cursor" {
		r.Limitations = append(r.Limitations, initGrokNotice(o.grokTransport))
	}
	if o.agent == "antigravity" {
		r.Limitations = append(r.Limitations, initAntigravityNotice)
	}
	if o.agent == "acp" {
		r.Limitations = append(r.Limitations, initACPNotice)
	}
	if text := requestFolderSetupText(cfg); text != "" {
		r.Limitations = append(r.Limitations, text)
	}
	for _, p := range agentReachProblems(e.ctx, cfg) {
		r.Limitations = append(r.Limitations, "Sandbox: "+p.Text+". "+p.Fix+".")
	}
	if o.withGoal {
		r.TaskPath = filepath.Join(o.directory, "task.md")
		r.Goal = &initGoalReport{PromptContext: true, TitleSource: "loop_name", SpecificationSource: "task_snapshot"}
		if o.goalFile != "" {
			r.TaskPath, r.TaskSource, r.TaskBinding, r.Goal.SpecificationSource = o.goalFile, "file", "reference", "goal_file"
		}
		if o.goalText != "" {
			r.TaskPath, r.TaskSource, r.TaskBinding, r.Goal.SpecificationSource = filepath.Join(o.directory, "state", goaltext.FileName), "goal_text", "snapshot", "goal_text"
		}
		if goal != nil {
			summary := goal.Summary()
			r.Goal.Record = &summary
		}
	}
	if o.noProgressTimeout != 0 {
		r.Limits.NoProgressTimeout = o.noProgressTimeout.String()
	}
	r.Limits.LaneProgress = o.laneProgress
	r.Report = orDefault(o.report, initReportOff)
	if a := o.agreement; a != nil {
		r.WorkingAgreement, r.WorkingAgreementReason = a.State, a.Reason
		if a.State == initAgreementSet || a.State == initAgreementPlanned || a.State == initAgreementUnconfirmed {
			r.WorkingAgreementPreset = a.Answers.Preset
		}
	}
	if o.dryRun {
		r.Outcome = "preview"
	}
	if o.taskFile == "-" {
		r.TaskSource = "stdin"
	} else if o.taskFile != "" {
		r.TaskSource = "file"
	}
	if d := o.decisions; d != nil {
		r.DecisionsRecord = &initDecisionsReport{Path: d.Path, Source: d.Source, From: d.From}
	}
	if m := o.memoryDir; m != nil {
		r.MemoryDir = &initMemoryDirReport{Path: m.Path, Source: m.Source, From: m.From}
	}
	if p := cfg.Loop.ModelPolicy; p != nil {
		r.ModelPolicy = &initModelPolicyReport{Label: p.Label, Revision: p.Digest(), Source: "named"}
		if o.modelPolicyFrom != "" {
			r.ModelPolicy.Source, r.ModelPolicy.From = "inherited", o.modelPolicyFrom
		}
	}
	if name := cfg.Loop.RouteProfile; name != "" {
		r.RouteProfile = &initRouteProfileReport{Name: name, From: o.routeProfileFrom}
	}
	r.Role, r.CoordinatorProfile = initRoleName(o), o.coordinator
	r.AgentPermissions = o.permissions
	r.NewThreadOffer = o.offer
	r.ContextImport = importReportOf(o)
	r.Routes = "none"
	if cfg.Loop.FollowsStandard() {
		r.Routes = config.RoutesStandard
	} else if cfg.FallbackSet != nil {
		r.Routes = "own"
	}
	r.Limits.FailoverOn = append([]string{}, cfg.Loop.Errors.FailoverOn...)
	if fs := cfg.FallbackSet; fs != nil {
		for _, c := range fs.Candidates {
			ref := initFallbackRef{ID: c.ID, Target: initTargetOf(c.Agent)}
			if isNewThreadCandidate(c) {
				var b strings.Builder
				printNewThreadPlan(&b, cfg.Loop.Provider, c, initNewThreadOff)
				ref.NewThread = &initNewThread{Provider: c.Provider, Model: c.BB.Model, Reasoning: c.BB.Reasoning, Permission: c.BB.NewThreadPermission(),
					ChildrenFollow: c.BB.ChildrenFollow(), Successors: c.BB.ReplacesChildren(), Text: strings.TrimSpace(b.String()),
					Readiness: takeoverReadiness(cfg, c.Provider, c.Group, time.Now())}
			}
			r.Fallbacks = append(r.Fallbacks, ref)
		}
		r.Probes = &initProbePolicy{fs.Probe.Every.String(), fs.Probe.TTL.String(), fs.Probe.DailyCap, true, true}
	}
	if err := json.NewEncoder(e.stdout).Encode(r); err != nil {
		e.errf("init: could not write JSON result; setup files may already exist")
		return exitFailed
	}
	return exitOK
}

func serviceInstallCommand(cfgPath string) []string {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return nil
	}
	return []string{keepgoingExecutable(), "service", "install", "-c", cfgPath}
}
