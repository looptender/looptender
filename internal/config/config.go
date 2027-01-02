package config

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	snapfile "github.com/looptender/looptender/internal/snapshot"
	"gopkg.in/yaml.v3"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/goaltext"
	"github.com/looptender/looptender/internal/wakecache"
)

type Duration struct{ time.Duration }

func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	var s string
	if err := n.Decode(&s); err != nil {
		return err
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", s, err)
	}
	d.Duration = v
	return nil
}

func (d Duration) MarshalYAML() (any, error) { return d.String(), nil }

type Config struct {
	Version int  `yaml:"version"`
	Loop    Loop `yaml:"loop"`

	FallbackSet            *Fallbacks  `yaml:"-"`
	RouteList              RouteStatus `yaml:"-"`
	TimingStepsUnavailable string      `yaml:"-"`
	routesSource           sourceSnapshot
	source                 sourceSnapshot
	notLoaded              bool
	readAt                 time.Time
}

type Loop struct {
	Memory                 *Memory                 `yaml:"memory,omitempty"`
	AssignmentLifecycle    bool                    `yaml:"assignment_lifecycle,omitempty"`
	AssignmentCompletion   bool                    `yaml:"assignment_completion,omitempty"`
	AssignmentCoordination *AssignmentCoordination `yaml:"assignment_coordination,omitempty"`
	Name                   string                  `yaml:"name"`
	StateDir               string                  `yaml:"state_dir"`
	Agent                  `yaml:",inline"`

	Prompt              string      `yaml:"prompt,omitempty"`
	PromptFile          string      `yaml:"prompt_file,omitempty"`
	PromptGoal          bool        `yaml:"prompt_goal,omitempty"`
	PromptGoalOnChange  bool        `yaml:"prompt_goal_on_change,omitempty"`
	GoalTextFile        string      `yaml:"goal_text_file,omitempty"`
	LanesOwnFoldersOnly bool        `yaml:"lanes_own_folders_only,omitempty"`
	LaneRoutes          []LaneRoute `yaml:"lane_routes,omitempty"`
	PRBacklog           *PRBacklog  `yaml:"pr_backlog,omitempty"`
	PromptContext       bool        `yaml:"prompt_context,omitempty"`
	HandoffFile         string      `yaml:"handoff_file,omitempty"`

	UsageCollection      bool         `yaml:"usage_collection,omitempty"`
	Progress             Progress     `yaml:"progress"`
	Window               *Window      `yaml:"window,omitempty"`
	Errors               ErrorRules   `yaml:"errors"`
	Refusal              RefusalRules `yaml:"refusal,omitempty"`
	Fallbacks            string       `yaml:"fallbacks,omitempty"`
	Routes               string       `yaml:"routes,omitempty"`
	RoutesAllow          []string     `yaml:"routes_allow,omitempty"`
	RouteProfile         string       `yaml:"route_profile,omitempty"`
	Metered              *Metered     `yaml:"metered,omitempty"`
	Report               *Report      `yaml:"report,omitempty"`
	Yield                *Yield       `yaml:"yield,omitempty"`
	Daemon               Daemon       `yaml:"daemon"`
	Network              Network      `yaml:"network,omitempty"`
	TickTimeout          Duration     `yaml:"tick_timeout,omitempty"`
	tickTimeoutDefaulted bool
	Limits               Limits `yaml:"limits,omitempty"`

	SwitchBack    SwitchBack     `yaml:"switch_back"`
	SwitchAt      float64        `yaml:"switch_at,omitempty"`
	HoldAt        *HoldAtConfig  `yaml:"hold_at,omitempty"`
	Probe         Probe          `yaml:"probe"`
	Timing        *Timing        `yaml:"timing,omitempty"`
	ContextWindow *ContextWindow `yaml:"context_window,omitempty"`
	ModelPolicy   *ModelPolicy   `yaml:"model_policy,omitempty"`
	OwnerTiming   OwnerTiming    `yaml:"-"`
}

type HoldAtConfig struct {
	Window string  `yaml:"window,omitempty"`
	Share  float64 `yaml:"share"`
}

type Timing struct {
	Enabled       bool     `yaml:"enabled,omitempty"`
	Windows       []string `yaml:"windows,omitempty"`
	NearReset     Duration `yaml:"near_reset,omitempty"`
	ProbeEvery    Duration `yaml:"probe_every,omitempty"`
	Steps         []string `yaml:"steps,omitempty"`
	Ceiling       string   `yaml:"ceiling,omitempty"`
	UnusedAtLeast float64  `yaml:"unused_at_least,omitempty"`
	DownAt        float64  `yaml:"down_at,omitempty"`
	MinOnStep     Duration `yaml:"min_on_step,omitempty"`
	Reserve       float64  `yaml:"reserve,omitempty"`
}

func (l Loop) TimingOn() bool { return l.Timing != nil && l.Timing.Enabled }

func (t Timing) StepIndex(id string) int {
	for i, s := range t.Steps {
		if s == id {
			return i
		}
	}
	return -1
}

func (c *Config) checkTimingSteps() error {
	l := c.Loop
	if !l.TimingOn() {
		return nil
	}
	var errs []string
	reasoning := false
	for _, id := range l.Timing.Steps {
		if id == "primary" {
			continue
		}
		var cand *Candidate
		if c.FallbackSet != nil {
			if f, ok := c.FallbackSet.Find(id); ok {
				cand = &f
			}
		}
		switch {
		case cand == nil:
			errs = append(errs, fmt.Sprintf("loop.timing.steps: %q is not a fallback in %s", id, l.timingRouteSource()))
		case cand.Group != l.Group:
			errs = append(errs, fmt.Sprintf("loop.timing.steps: %q is on account group %q, not the first route's %q; timing only moves between routes on one allowance", id, cand.Group, l.Group))
		case cand.Disabled:
			errs = append(errs, fmt.Sprintf("loop.timing.steps: %q is switched off in %s", id, l.timingRouteSource()))
		case l.BB != nil && (cand.Adapter != "bb" || cand.BB == nil || cand.BB.NewThread || cand.BB.Thread != l.BB.Thread):
			errs = append(errs, fmt.Sprintf("loop.timing.steps: %q is not on the loop's own BB thread; a step must never start a new conversation", id))
		case l.BB != nil && cand.BB.Model == "" && cand.BB.Reasoning == "":
			errs = append(errs, fmt.Sprintf("loop.timing.steps: %q sets neither bb.model nor bb.reasoning, so stepping to it would change nothing", id))
		default:
			reasoning = reasoning || cand.BB != nil && cand.BB.Reasoning != ""
		}
	}
	if reasoning && l.BB != nil && l.BB.Reasoning == "" {
		errs = append(errs, "loop.timing.steps: a step sets bb.reasoning, so loop.bb.reasoning is needed too, so that returning to primary can set it back")
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

func (l Loop) timingRouteSource() string {
	if l.FollowsStandard() {
		return "the resolved standard route list"
	}
	return l.Fallbacks
}

type Limits struct {
	NoProgressTimeout  Duration `yaml:"no_progress_timeout,omitempty"`
	Deadline           string   `yaml:"deadline,omitempty"`
	MaxSends           int64    `yaml:"max_sends,omitempty"`
	MaxTokens          int64    `yaml:"max_tokens,omitempty"`
	MaxCostEstimate    float64  `yaml:"max_cost_estimate,omitempty"`
	MaxNewThreads      int      `yaml:"max_new_threads,omitempty"`
	MaxPersonThreads   int      `yaml:"max_person_threads,omitempty"`
	MaxChildSuccessors int      `yaml:"max_child_successors,omitempty"`
}

const MaxCostEstimateCeiling = 1_000_000.0

func (l Limits) DeadlineReached(now time.Time) bool {
	deadline, err := time.Parse(time.RFC3339, l.Deadline)
	return err == nil && !now.Before(deadline)
}

func (l Limits) PersonThreads() int {
	if l.MaxPersonThreads <= 0 {
		return DefaultMaxPersonThreads
	}
	return l.MaxPersonThreads
}

func (l Limits) Configured() []string {
	names := []string{}
	if l.Deadline != "" {
		names = append(names, "deadline")
	}
	if l.MaxSends > 0 {
		names = append(names, "max_sends")
	}
	if l.MaxTokens > 0 {
		names = append(names, "max_tokens")
	}
	if l.MaxCostEstimate > 0 {
		names = append(names, "max_cost_estimate")
	}
	if l.NoProgressTimeout.Duration > 0 {
		names = append(names, "no_progress_timeout")
	}
	return names
}

const ObservedBoundsNote = "no loop-wide limit is configured, and none is needed to bound sends: an observed session is sent nothing"

const UnboundedWarning = "no loop-wide limit is configured (loop.limits deadline, max_sends or no_progress_timeout); automatic sends repeat until complete, stop, pause or a hold"

type SwitchBack struct {
	Enabled         bool     `yaml:"enabled,omitempty"`
	MinAfter        Duration `yaml:"min_after,omitempty"`
	RetryEvery      Duration `yaml:"retry_every,omitempty"`
	RetryMax        Duration `yaml:"retry_max,omitempty"`
	MinOnRoute      Duration `yaml:"min_on_route,omitempty"`
	MaxProbesPerDay int      `yaml:"max_probes_per_day,omitempty"`
	Early           bool     `yaml:"early,omitempty"`
}

type Progress struct {
	Repositories        []string     `yaml:"repositories,omitempty"`
	Lanes               bool         `yaml:"lanes,omitempty"`
	LaneExtensions      int          `yaml:"lane_extensions,omitempty"`
	LaneSlots           int          `yaml:"lane_slots,omitempty"`
	UnreadChecks        int          `yaml:"unread_worktree_checks,omitempty"`
	StallAfter          Duration     `yaml:"stall_after,omitempty"`
	MinWakeInterval     Duration     `yaml:"min_wake_interval,omitempty"`
	MaxNudges           int          `yaml:"max_nudges,omitempty"`
	StopHungTurn        bool         `yaml:"stop_hung_turn,omitempty"`
	FlagAfterSends      *FlagCount   `yaml:"flag_after_sends,omitempty"`
	FlagAfterErrors     *FlagCount   `yaml:"flag_after_errors,omitempty"`
	IdleSpacing         *IdleSpacing `yaml:"idle_spacing,omitempty"`
	PromptCacheLifetime Duration     `yaml:"prompt_cache_lifetime,omitempty"`
}

func (p Progress) LaneExtensionsAllowed() int {
	if p.LaneExtensions > 0 {
		return p.LaneExtensions
	}
	return decide.DefaultLaneExtensions
}

func (p Progress) UnreadChecksAllowed() int {
	if p.UnreadChecks > 0 {
		return p.UnreadChecks
	}
	return decide.DefaultUnreadChecks
}

func (p Progress) CacheLifetime() time.Duration {
	if d := p.PromptCacheLifetime.Duration; d > 0 {
		return d
	}
	return wakecache.DefaultLifetime
}

type IdleSpacing struct {
	First     Duration  `yaml:"first,omitempty"`
	Max       Duration  `yaml:"max,omitempty"`
	HoldAfter FlagCount `yaml:"hold_after,omitempty"`
}

const (
	DefaultIdleSpacingFirst = 10 * time.Minute
	DefaultIdleSpacingMax   = 2 * time.Hour
	maxIdleSpacing          = 24 * time.Hour
)

func (p Progress) IdleSpacingWaits() (first, max time.Duration) {
	if p.IdleSpacing == nil {
		return 0, 0
	}
	return p.IdleSpacing.First.Duration, p.IdleSpacing.Max.Duration
}

func (p Progress) IdleSpacingHoldAfter() int {
	if p.IdleSpacing == nil {
		return 0
	}
	return int(p.IdleSpacing.HoldAfter)
}

type FlagCount int

func (c *FlagCount) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.Tag != "!!int" {
		return fmt.Errorf("line %d: %q is not a whole number", n.Line, n.Value)
	}
	var v int
	if err := n.Decode(&v); err != nil {
		return err
	}
	*c = FlagCount(v)
	return nil
}

const (
	DefaultFlagAfterSends  = 6
	DefaultFlagAfterErrors = 4
	maxFlagAfter           = 1000
)

func (p Progress) SendsFlag() int {
	if p.FlagAfterSends == nil {
		return DefaultFlagAfterSends
	}
	return int(*p.FlagAfterSends)
}

func (p Progress) ErrorsFlag() int {
	if p.FlagAfterErrors == nil {
		return DefaultFlagAfterErrors
	}
	return int(*p.FlagAfterErrors)
}

type Window struct {
	TZ   string              `yaml:"tz"`
	Days map[string][]string `yaml:"days"`
}

type ErrorRules struct {
	MaxReprompts      int      `yaml:"max_reprompts,omitempty"`
	Backoff           Duration `yaml:"backoff,omitempty"`
	FailoverOn        []string `yaml:"failover_on,omitempty"`
	WaitIfResetWithin Duration `yaml:"wait_if_reset_within,omitempty"`
	ReportWaitAfter   Duration `yaml:"report_wait_after,omitempty"`
}

type Report struct {
	BBPush     *BBPushReport `yaml:"bb_push,omitempty"`
	Delivery   string        `yaml:"delivery,omitempty"`
	UserEnv    string        `yaml:"user_env,omitempty"`
	URLEnv     string        `yaml:"url_env,omitempty"`
	SecretEnv  string        `yaml:"secret_env,omitempty"`
	SecretFile string        `yaml:"secret_file,omitempty"`
	Source     string        `yaml:"source,omitempty"`
	Scheme     string        `yaml:"scheme,omitempty"`
	Format     string        `yaml:"format,omitempty"`
	Events     []string      `yaml:"events,omitempty"`
	Timeout    Duration      `yaml:"timeout,omitempty"`
}

type Yield struct {
	BusyCommand []string `yaml:"busy_command"`
	Timeout     Duration `yaml:"timeout,omitempty"`
}

type Network struct {
	Check       string   `yaml:"check,omitempty"`
	URL         string   `yaml:"url,omitempty"`
	Command     []string `yaml:"command,omitempty"`
	Timeout     Duration `yaml:"timeout,omitempty"`
	VerifyAfter Duration `yaml:"verify_after,omitempty"`
}

func (n Network) Enabled() bool { return n.Check == "on" }

func (l Loop) NetworkCheckTimeout() time.Duration {
	if !l.Network.Enabled() {
		return 0
	}
	room := l.TickTimeout.Duration - MinTickTimeout
	if room < time.Second {
		return 0
	}
	return min(l.Network.Timeout.Duration, room)
}

func (l Loop) NetworkCheckWarning() string {
	if !l.Network.Enabled() {
		return ""
	}
	got, want := l.NetworkCheckTimeout(), l.Network.Timeout.Duration
	switch {
	case got == 0:
		return fmt.Sprintf("loop.tick_timeout (%s) leaves no room for the connectivity check, so it is not made and nothing waits for the network; set tick_timeout to at least %s", l.TickTimeout.Duration, MinTickTimeout+want)
	case got < want:
		return fmt.Sprintf("loop.tick_timeout (%s) leaves %s for the connectivity check instead of network.timeout (%s); set tick_timeout to at least %s", l.TickTimeout.Duration, got, want, MinTickTimeout+want)
	}
	return ""
}

const (
	DefaultNetworkTimeout     = 8 * time.Second
	DefaultNetworkVerifyAfter = time.Hour
)

type Daemon struct {
	Interval            Duration `yaml:"interval,omitempty"`
	ControlPoll         Duration `yaml:"control_poll,omitempty"`
	AdoptInstalledBuild *bool    `yaml:"adopt_installed_build,omitempty"`
}

func (d Daemon) AdoptsInstalledBuild() bool {
	return d.AdoptInstalledBuild == nil || *d.AdoptInstalledBuild
}

const (
	DefaultStallAfter         = 30 * time.Minute
	DefaultMinWakeInterval    = 60 * time.Minute
	DefaultMaxReprompts       = 3
	DefaultMaxNewThreads      = 3
	MaxNewThreadsCeiling      = 10
	DefaultMaxPersonThreads   = 3
	MaxPersonThreadsCeiling   = 10
	DefaultMaxChildSuccessors = 10
	MaxChildSuccessorsCeiling = 50
	ChildSuccessorsPerRun     = 5
	MinNewThreadInterval      = time.Hour
	DefaultMaxNudges          = 3
	DefaultBackoff            = 10 * time.Minute
	DefaultWaitIfResetWithin  = 30 * time.Minute
	DefaultReportWaitAfter    = 6 * time.Hour
	DefaultProcessTimeout     = 20 * time.Second
	DefaultBBCLI              = "bb"
	DefaultDaemonInterval     = 5 * time.Minute
	DefaultTickTimeout        = 3 * time.Minute
	DefaultControlPoll        = 2 * time.Second
	DefaultReportTimeout      = 20 * time.Second
	DefaultYieldTimeout       = 10 * time.Second
	DefaultSwitchBackAfter    = time.Hour
	DefaultSwitchBackRetry    = 30 * time.Minute
	DefaultSwitchBackRetryMax = 4 * time.Hour
	DefaultSwitchBackMinOn    = 30 * time.Minute
	DefaultSwitchBackProbes   = 12
	DefaultTimingNearReset    = 6 * time.Hour
	DefaultTimingProbeEvery   = 12 * time.Hour
	DefaultTimingMinOnStep    = 2 * time.Hour
	DefaultTimingUnused       = 0.25
	DefaultTimingDownAt       = 0.95
)

var ReportEvents = []string{"wake", "nudge", "reprompt", "handoff", "degraded", "recovered", "await_user", "complete", "stop", "error", "probe_failed", "switch_back", "network_wait", "limit_wait", "child_error", "child_recovery", "check_gap", "hung_turn", "refusal_streak", "timing", "model_switch", "peer_overdue", "test", "away"}

var DefaultReportEvents = []string{"handoff", "switch_back", "timing", "model_switch", "degraded", "recovered", "await_user", "limit_wait", "network_wait", "child_error", "child_recovery", "refusal_streak", "peer_overdue", "complete", "stop", "error"}

var (
	nameRE         = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	timeRE         = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	windowKeyRE    = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	holdAtWindowRE = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)
	days           = map[string]bool{"Mon": true, "Tue": true, "Wed": true, "Thu": true, "Fri": true, "Sat": true, "Sun": true}
)

const MaxFileBytes = 4 << 20

func Load(path string) (*Config, error) {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	raw, err := snapfile.ReadRegular(path, MaxFileBytes)
	if err != nil {
		return nil, err
	}
	cfg, err := parseResolvedConfig(path, raw)
	if err != nil {
		return nil, err
	}
	l := &cfg.Loop
	if l.Fallbacks != "" {
		fb, err := LoadFallbacks(l.Fallbacks)
		if err != nil {
			return nil, err
		}
		cfg.FallbackSet = fb
		cfg.RouteList = RouteStatus{Source: "own"}
		if err := cfg.Loop.fitTickTimeout(fb.Probe.Timeout.Duration); err != nil {
			return nil, err
		}
		if err := cfg.Loop.checkInPlace(fb); err != nil {
			return nil, fmt.Errorf("%s: %w", l.Fallbacks, err)
		}
	} else if l.FollowsStandard() {
		cfg.loadStandardRoutes()
	}
	cfg.leaveOutBillingMismatches()
	l.OwnerTiming = ownerTiming()
	if err := cfg.checkTimingSteps(); err != nil {
		if !l.FollowsStandard() {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		cfg.TimingStepsUnavailable = err.Error()
		cfg.RouteList.Warnings = append(cfg.RouteList.Warnings, "timing preview unavailable: "+err.Error())
	}
	return cfg, nil
}

func (l *Loop) ResolvedStateDir(configPath string) string {
	return resolve(filepath.Dir(configPath), l.StateDir)
}

func parseResolvedConfig(path string, raw []byte) (*Config, error) {
	cfg, err := Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	cfg.source = snapshot(path, raw)
	cfg.readAt = time.Now().UTC()
	base := filepath.Dir(path)
	l := &cfg.Loop
	l.StateDir = l.ResolvedStateDir(path)
	if err := l.Memory.resolve(base); err != nil {
		return nil, err
	}
	for _, p := range []*string{&l.PromptFile, &l.HandoffFile, &l.Fallbacks, &l.GoalTextFile} {
		if *p != "" {
			*p = resolve(base, *p)
		}
	}
	if l.GoalTextFile != "" && !goaltext.Inside(l.StateDir, l.GoalTextFile) {
		return nil, fmt.Errorf("%s: loop.goal_text_file must be %s in the loop's own state folder", path, goaltext.FileName)
	}
	if l.Report != nil && l.Report.SecretFile != "" {
		l.Report.SecretFile = resolve(base, l.Report.SecretFile)
	}
	for i, r := range l.Progress.Repositories {
		l.Progress.Repositories[i] = resolve(base, r)
	}
	l.Agent.resolvePaths(base)
	for i := range l.LaneRoutes {
		l.LaneRoutes[i].Agent.resolvePaths(base)
	}
	l.Probe.CLI = resolveExec(base, l.Probe.CLI)
	resolveArgv(base, l.Probe.Command)
	if l.Probe.Workdir != "" {
		l.Probe.Workdir = resolve(base, l.Probe.Workdir)
	}
	resolveArgv(base, l.Network.Command)
	if l.Yield != nil {
		resolveArgv(base, l.Yield.BusyCommand)
	}
	return cfg, nil
}

const TickTimeoutProbeMargin = 90 * time.Second

const MinTickTimeout = 160 * time.Second

const TickTail = 90 * time.Second

const TickTimeoutSchedulerNote = 3*time.Minute + 15*time.Second

func (l *Loop) fitTickTimeout(probeTimeout time.Duration) error {
	need := probeTimeout + TickTimeoutProbeMargin
	if l.TickTimeout.Duration >= need {
		return nil
	}
	if !l.tickTimeoutDefaulted {
		return fmt.Errorf("loop.tick_timeout (%s) must be at least fallbacks probe.timeout plus %s (%s), or scheduled probes could never run", l.TickTimeout.Duration, TickTimeoutProbeMargin, need)
	}
	l.TickTimeout.Duration = need
	return nil
}

func (l Loop) TickTimeoutGrown() bool {
	return l.tickTimeoutDefaulted && l.TickTimeout.Duration > DefaultTickTimeout
}

func (l Loop) TickTimeoutWarning() string {
	if l.TickTimeout.Duration <= TickTimeoutSchedulerNote {
		return ""
	}
	return fmt.Sprintf("loop.tick_timeout is %s, so a check may take up to %s; an external scheduler's own timeout must be longer than that, or a slow check is killed before it records anything", l.TickTimeout.Duration, l.TickTimeout.Duration+TickTail)
}

func checkAntigravityModes(raw []byte) error {
	if !bytes.Contains(raw, []byte("antigravity")) {
		return nil
	}
	type route struct {
		Antigravity struct {
			Mode yaml.Node `yaml:"mode"`
		} `yaml:"antigravity"`
	}
	var doc struct {
		Loop       route   `yaml:"loop"`
		Candidates []route `yaml:"candidates"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return err
	}
	for _, a := range append(doc.Candidates, doc.Loop) {
		n := a.Antigravity.Mode
		if n.Kind != 0 && (n.Tag != "!!str" || !ValidAntigravityMode(n.Value)) {
			return errors.New(AntigravityModeError)
		}
	}
	return nil
}

func Parse(raw []byte) (*Config, error) {
	if err := checkAntigravityModes(raw); err != nil {
		return nil, err
	}
	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, err
	}
	if cfg.Loop.RouteProfile == "" && namesRouteProfile(raw) {
		return nil, errors.New("loop.route_profile is present but empty: name a profile in the standard list, or remove the key to follow the default order")
	}
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func namesRouteProfile(raw []byte) bool {
	var keys struct {
		Loop struct {
			RouteProfile yaml.Node `yaml:"route_profile"`
		} `yaml:"loop"`
	}
	return yaml.Unmarshal(raw, &keys) != nil || keys.Loop.RouteProfile.Kind != 0
}

func (c *Config) applyDefaults() {
	l := &c.Loop
	l.Agent.applyDefaults()
	for i := range l.LaneRoutes {
		l.LaneRoutes[i].Agent.applyDefaults()
	}
	if l.Group == "" {
		l.Group = "primary"
	}
	setDur(&l.Progress.StallAfter, DefaultStallAfter)
	setDur(&l.Progress.MinWakeInterval, DefaultMinWakeInterval)
	if l.Progress.MaxNudges == 0 {
		l.Progress.MaxNudges = DefaultMaxNudges
	}
	if s := l.Progress.IdleSpacing; s != nil {
		setDur(&s.First, DefaultIdleSpacingFirst)
		setDur(&s.Max, max(DefaultIdleSpacingMax, s.First.Duration))
	}
	if l.Errors.MaxReprompts == 0 {
		l.Errors.MaxReprompts = DefaultMaxReprompts
	}
	if l.Limits.MaxNewThreads == 0 {
		l.Limits.MaxNewThreads = DefaultMaxNewThreads
	}
	if l.Limits.MaxPersonThreads == 0 {
		l.Limits.MaxPersonThreads = DefaultMaxPersonThreads
	}
	if l.Limits.MaxChildSuccessors == 0 {
		l.Limits.MaxChildSuccessors = DefaultMaxChildSuccessors
	}
	setDur(&l.Errors.Backoff, DefaultBackoff)
	setDur(&l.Errors.WaitIfResetWithin, DefaultWaitIfResetWithin)
	setDur(&l.Errors.ReportWaitAfter, DefaultReportWaitAfter)
	if l.Errors.FailoverOn == nil {
		l.Errors.FailoverOn = []string{"rate_limit"}
	}
	setDur(&l.SwitchBack.MinAfter, DefaultSwitchBackAfter)
	setDur(&l.SwitchBack.RetryEvery, DefaultSwitchBackRetry)
	setDur(&l.SwitchBack.RetryMax, max(DefaultSwitchBackRetryMax, l.SwitchBack.RetryEvery.Duration))
	setDur(&l.SwitchBack.MinOnRoute, DefaultSwitchBackMinOn)
	if l.SwitchBack.MaxProbesPerDay == 0 {
		l.SwitchBack.MaxProbesPerDay = DefaultSwitchBackProbes
	}
	if t := l.Timing; t != nil {
		setDur(&t.NearReset, DefaultTimingNearReset)
		setDur(&t.ProbeEvery, DefaultTimingProbeEvery)
		setDur(&t.MinOnStep, DefaultTimingMinOnStep)
		if t.UnusedAtLeast == 0 {
			t.UnusedAtLeast = DefaultTimingUnused
		}
		if t.DownAt == 0 {
			t.DownAt = DefaultTimingDownAt
		}
		if t.Ceiling == "" && len(t.Steps) > 0 {
			t.Ceiling = t.Steps[len(t.Steps)-1]
		}
	}
	if l.Probe.Kind == "" {
		switch {
		case l.Adapter == "acp":
			l.Probe.Kind = "acp"
		case l.Provider == "claude-code":
			l.Probe.Kind = "claude"
		case l.Provider == "codex":
			l.Probe.Kind = "codex"
		case l.Provider == "antigravity":
			l.Probe.Kind = "antigravity"
		case l.Provider == "cursor":
			if l.Cursor != nil && l.Cursor.ACP() {
				l.Probe.Kind = "grok"
			}
		}
	}
	if l.AssignmentCoordination != nil && l.AssignmentCoordination.MaxEvidenceAge.Duration == 0 {
		l.AssignmentCoordination.MaxEvidenceAge.Duration = 30 * time.Minute
	}
	if l.PRBacklog != nil {
		l.PRBacklog.defaults()
	}
	setDur(&l.Daemon.Interval, DefaultDaemonInterval)
	l.tickTimeoutDefaulted = l.TickTimeout.Duration == 0
	setDur(&l.TickTimeout, DefaultTickTimeout)
	setDur(&l.Daemon.ControlPoll, DefaultControlPoll)
	if r := l.Report; r != nil {
		if r.Format == "" {
			r.Format = "standard"
		}
		if r.Format == "bb-push" {
			if r.Scheme == "" {
				r.Scheme = "bb-push"
			}
		} else if r.Format == "pushover" {
			if r.URLEnv == "" {
				r.URLEnv = "LOOPTENDER_PUSHOVER_API_URL"
			}
			if r.SecretEnv == "" {
				r.SecretEnv = "LOOPTENDER_PUSHOVER_APP_TOKEN"
			}
			if r.UserEnv == "" {
				r.UserEnv = "LOOPTENDER_PUSHOVER_USER_KEY"
			}
			if r.Scheme == "" {
				r.Scheme = "pushover"
			}
		} else if r.Format == "discord" {
			if r.URLEnv == "" {
				r.URLEnv = "LOOPTENDER_DISCORD_WEBHOOK_URL"
			}
			if r.Scheme == "" {
				r.Scheme = "discord-webhook"
			}
		} else if r.Format == "slack" {
			if r.URLEnv == "" {
				r.URLEnv = "LOOPTENDER_SLACK_WEBHOOK_URL"
			}
			if r.Scheme == "" {
				r.Scheme = "slack-webhook"
			}
		} else if r.Format == "ntfy" {
			if r.URLEnv == "" {
				r.URLEnv = "LOOPTENDER_NTFY_URL"
			}
			if r.SecretEnv == "" {
				r.SecretEnv = "LOOPTENDER_NTFY_TOKEN"
			}
			if r.Scheme == "" {
				r.Scheme = "bearer"
			}
		} else if r.Format == "telegram" {
			if r.URLEnv == "" {
				r.URLEnv = "LOOPTENDER_TELEGRAM_API_URL"
			}
			if r.SecretEnv == "" {
				r.SecretEnv = "LOOPTENDER_TELEGRAM_BOT_TOKEN"
			}
			if r.Scheme == "" {
				r.Scheme = "telegram-bot"
			}
		} else {
			if r.URLEnv == "" {
				r.URLEnv = envvar.WebhookURL.Name()
			}
			if r.SecretEnv == "" {
				r.SecretEnv = envvar.WebhookSecret.Name()
			}
			if r.Scheme == "" {
				r.Scheme = "standard-webhooks"
			}
		}
		if r.Source == "" && !r.LabelsDevice() {
			r.Source = l.Name
		}
		if len(r.Events) == 0 {
			if r.Format == "bb-push" {
				r.Events = []string{"await_user", "child_error", "complete"}
			} else {
				r.Events = DefaultReportEvents
			}
		}
		setDur(&r.Timeout, DefaultReportTimeout)
	}
	if l.Network.Check == "" {
		l.Network.Check = "on"
	}
	setDur(&l.Network.Timeout, DefaultNetworkTimeout)
	setDur(&l.Network.VerifyAfter, DefaultNetworkVerifyAfter)
	if y := l.Yield; y != nil {
		setDur(&y.Timeout, DefaultYieldTimeout)
	}
}

func setDur(d *Duration, v time.Duration) {
	if d.Duration == 0 {
		d.Duration = v
	}
}

func (c *Config) Validate() error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	if c.Version != 1 {
		add("version must be 1")
	}
	l := c.Loop
	if err := l.Memory.Validate(); err != nil {
		add("%s", err)
	}
	keyShapedEnv(l, "loop.", add)
	errs = append(errs, l.laneRouteProblems()...)
	for _, p := range l.meteredProblems() {
		add("loop.metered: %s", p)
	}
	if why := l.meteredSkip("primary", l.Agent); why != "" {
		add("loop.billing metered: %s", why)
	}
	if !nameRE.MatchString(l.Name) {
		add("loop.name must be lowercase letters, digits, and hyphens")
	}
	if l.StateDir == "" {
		add("loop.state_dir is required")
	}
	if d := l.Limits.NoProgressTimeout.Duration; d != 0 {
		if d < time.Minute {
			add("loop.limits.no_progress_timeout must be zero or at least 1m")
		}
		if len(l.Progress.Repositories) == 0 {
			add("loop.limits.no_progress_timeout requires progress.repositories")
		}
	}
	if n := l.Progress.LaneExtensions; n < 0 || n > decide.MaxLaneExtensions {
		add("progress.lane_extensions must be from 0 (the default, %d) to %d", decide.DefaultLaneExtensions, decide.MaxLaneExtensions)
	}
	if n := l.Progress.UnreadChecks; n < 0 || n > decide.MaxUnreadChecks {
		add("progress.unread_worktree_checks must be from 0 (the default, %d) to %d", decide.DefaultUnreadChecks, decide.MaxUnreadChecks)
	}
	if n := l.Progress.LaneSlots; n != 0 && (n < decide.MinLaneSlots || n > decide.MaxLaneSlots) {
		add("progress.lane_slots must be from %d to %d, or left out for no notice", decide.MinLaneSlots, decide.MaxLaneSlots)
	}
	if l.Progress.LaneExtensions != 0 && !l.Progress.Lanes {
		add("progress.lane_extensions requires progress.lanes")
	}
	if l.Limits.MaxSends < 0 {
		add("loop.limits.max_sends must be nonnegative")
	}
	if l.Limits.MaxTokens < 0 {
		add("loop.limits.max_tokens must be nonnegative")
	}
	if math.IsNaN(l.Limits.MaxCostEstimate) || math.IsInf(l.Limits.MaxCostEstimate, 0) || l.Limits.MaxCostEstimate < 0 || l.Limits.MaxCostEstimate > MaxCostEstimateCeiling {
		add("loop.limits.max_cost_estimate must be finite and between 0 and %.0f", MaxCostEstimateCeiling)
	}
	if l.Limits.MaxChildSuccessors < 0 || l.Limits.MaxChildSuccessors > MaxChildSuccessorsCeiling {
		add("loop.limits.max_child_successors must be between 0 and %d (zero means the default)", MaxChildSuccessorsCeiling)
	}
	if l.Limits.MaxNewThreads < 0 || l.Limits.MaxNewThreads > MaxNewThreadsCeiling {
		add("loop.limits.max_new_threads must be between 0 and %d (zero means the default)", MaxNewThreadsCeiling)
	}
	if l.Limits.MaxPersonThreads < 0 || l.Limits.MaxPersonThreads > MaxPersonThreadsCeiling {
		add("loop.limits.max_person_threads must be between 0 and %d (zero means the default)", MaxPersonThreadsCeiling)
	}
	if l.BB != nil && l.BB.NewThread {
		add("loop.bb.new_thread is for fallback candidates only: the primary needs an existing thread")
	}
	if l.BB != nil && l.BB.SwitchInPlace {
		add("loop.bb.switch_in_place is for fallback candidates only: it says how the loop moves to that candidate")
	}
	if l.Limits.Deadline != "" {
		if _, err := time.Parse(time.RFC3339, l.Limits.Deadline); err != nil {
			add("loop.limits.deadline must be an RFC3339 timestamp with a timezone")
		}
	}
	errs = append(errs, l.Agent.validate("loop.")...)
	if l.TimingOn() && len(l.Timing.Steps) > 0 {
		if l.Adapter != "bb" || l.BB == nil {
			add("loop.timing.steps needs a loop on a BB thread for now: a step must never start a new conversation, and headless and Codex loops keep a separate session per route")
		} else if len(l.Timing.Steps) > 1 && l.BB.Model == "" {
			add("loop.timing.steps needs loop.bb.model, so that returning to primary can set the thread's model back")
		}
	}

	if l.Prompt == "" && l.PromptFile == "" && (!ObservedOnly(l.Adapter) || l.Agent.WakesObserved()) {
		add("one of loop.prompt or loop.prompt_file is required")
	}
	if l.Prompt != "" && l.PromptFile != "" {
		add("set only one of loop.prompt and loop.prompt_file")
	}
	if l.AssignmentCompletion && (!l.AssignmentLifecycle || l.Adapter != "bb" || l.BB == nil) {
		add("loop.assignment_completion requires assignment_lifecycle and a BB primary")
	}
	if l.AssignmentLifecycle && (l.Adapter != "bb" || l.BB == nil) && (l.Adapter != "antigravity" || l.Antigravity == nil) {
		add("loop.assignment_lifecycle requires a BB or Antigravity primary")
	}
	if p := l.AssignmentCoordination; p != nil {
		if !l.AssignmentLifecycle || l.Adapter != "bb" || l.BB == nil || p.MaxEvidenceAge.Duration < time.Minute || p.MaxEvidenceAge.Duration > 24*time.Hour {
			add("loop.assignment_coordination requires assignment_lifecycle, a BB primary, and max_evidence_age between 1m and 24h")
		}
	}
	if l.ModelPolicy != nil {
		l.ModelPolicy.validate(add)
	}
	if l.PRBacklog != nil {
		if err := l.PRBacklog.Policy().Validate(); err != nil {
			add("loop.pr_backlog: %v", err)
		}
	}
	if l.GoalTextFile != "" && !l.PromptGoal {
		add("loop.goal_text_file needs loop.prompt_goal: true")
	}
	if l.PromptGoalOnChange && !l.PromptGoal {
		add("loop.prompt_goal_on_change needs loop.prompt_goal: true")
	}
	if l.Progress.StallAfter.Duration < time.Minute {
		add("loop.progress.stall_after must be at least 1m")
	}
	if l.Progress.MinWakeInterval.Duration < time.Minute {
		add("loop.progress.min_wake_interval must be at least 1m")
	}
	if l.Progress.MaxNudges < 1 {
		add("loop.progress.max_nudges must be at least 1")
	}
	if d := l.Progress.PromptCacheLifetime.Duration; d != 0 && (d < time.Minute || d > 24*time.Hour) {
		add("loop.progress.prompt_cache_lifetime must be between 1m and 24h")
	}
	if s := l.Progress.IdleSpacing; s != nil {
		if s.First.Duration < time.Minute {
			add("loop.progress.idle_spacing.first must be at least 1m")
		}
		if s.Max.Duration < s.First.Duration || s.Max.Duration > maxIdleSpacing {
			add("loop.progress.idle_spacing.max must be at least idle_spacing.first and at most 24h")
		}
		if s.HoldAfter < 0 || s.HoldAfter > maxFlagAfter {
			add("loop.progress.idle_spacing.hold_after must be between 0 (off) and 1000")
		}
		if s.HoldAfter > 0 && len(l.Progress.Repositories) == 0 {
			add("loop.progress.idle_spacing.hold_after needs loop.progress.repositories: without them looptender cannot see a commit, so a working session could be held")
		}
	}
	for _, f := range []struct {
		name string
		v    *FlagCount
	}{{"flag_after_sends", l.Progress.FlagAfterSends}, {"flag_after_errors", l.Progress.FlagAfterErrors}} {
		if f.v != nil && (*f.v < 0 || *f.v > maxFlagAfter) {
			add("loop.progress.%s must be from 0 (off) to %d", f.name, maxFlagAfter)
		}
	}
	if a := l.Refusal.AskAfter; a != nil && (*a < 0 || *a > 1000) {
		add("loop.refusal.ask_after must be 0 (never ask) to 1000")
	}
	if l.Errors.MaxReprompts < 1 {
		add("loop.errors.max_reprompts must be at least 1")
	}
	if l.Errors.ReportWaitAfter.Duration < 0 {
		add("loop.errors.report_wait_after must not be negative")
	}
	for _, class := range l.Errors.FailoverOn {
		if DeclinedClass(class) {
			add("loop.errors.failover_on: %q is not allowed: a provider refusal or restriction is not a limit and never causes a handoff", class)
		} else if class == "spend" {
			add("loop.errors.failover_on: %q is not allowed: a metered route out of money holds the loop for a person and never causes a handoff", class)
		} else if !ValidErrorClass(class) || class == "none" || class == "unknown" {
			add("loop.errors.failover_on: %q is not allowed (use rate_limit, auth, overloaded, or network)", class)
		}
	}
	if l.TickTimeout.Duration < MinTickTimeout {
		add("loop.tick_timeout must be at least %s", MinTickTimeout)
	}
	if l.Daemon.Interval.Duration < 10*time.Second {
		add("loop.daemon.interval must be at least 10s")
	}
	if l.Daemon.ControlPoll.Duration < 100*time.Millisecond {
		add("loop.daemon.control_poll must be at least 100ms")
	}
	if w := l.Window; w != nil {
		if _, err := time.LoadLocation(w.TZ); err != nil {
			add("loop.window.tz: %v", err)
		}
		if len(w.Days) == 0 {
			add("loop.window.days must list at least one day")
		}
		for day, span := range w.Days {
			if !days[day] {
				add("loop.window.days: unknown day %q (use Mon..Sun)", day)
			}
			if len(span) != 2 || !timeRE.MatchString(span[0]) || !timeRE.MatchString(span[1]) {
				add("loop.window.days.%s must be [\"HH:MM\", \"HH:MM\"]", day)
			} else if span[0] == span[1] {
				add("loop.window.days.%s: start and end are equal; use [\"00:00\", \"23:59\"] for a whole day", day)
			}
		}
	}
	if r := l.Report; r != nil {
		if err := r.ValidateBBPush(); err != nil {
			add("%s", err)
		}
		if r.Format == "bb-push" && (l.Adapter != "bb" || l.BB == nil || l.BB.Thread != r.BBPushThread()) {
			add("loop.report.bb_push requires the configured BB primary thread")
		}
		if r.Format == "bb-push" && r.BBPush != nil && l.BB != nil && ((l.BB.Project != "" && l.BB.Project != r.BBPush.Project) || (l.BB.Environment != "" && l.BB.Environment != r.BBPush.Environment)) {
			add("loop.report.bb_push conflicts with configured BB project/environment")
		}
		if r.Delivery != "" && (r.Delivery != "pending" || r.Format != "sessionpipe") {
			add("loop.report.delivery must be pending with sessionpipe format, or absent")
		}
		if r.Scheme != "standard-webhooks" && r.Scheme != "bearer" && r.Scheme != "telegram-bot" && r.Scheme != "slack-webhook" && r.Scheme != "discord-webhook" && r.Scheme != "pushover" && r.Scheme != "bb-push" {
			add("loop.report.scheme must be standard-webhooks, bearer, telegram-bot, slack-webhook, discord-webhook, pushover or bb-push")
		}
		if r.Format != "standard" && r.Format != "text" && r.Format != "sessionpipe" && r.Format != "telegram" && r.Format != "ntfy" && r.Format != "slack" && r.Format != "discord" && r.Format != "pushover" && r.Format != "bb-push" {
			add("loop.report.format must be standard, text, sessionpipe, telegram, ntfy, slack, discord, pushover or bb-push")
		}
		if (r.Format == "pushover") != (r.Scheme == "pushover") {
			add("loop.report: pushover format requires pushover scheme exclusively")
		}
		if r.Format != "pushover" && r.UserEnv != "" {
			add("loop.report.user_env requires pushover format")
		}
		if (r.Format == "discord") != (r.Scheme == "discord-webhook") {
			add("loop.report: discord format requires discord-webhook scheme exclusively")
		}
		if r.Format == "discord" && r.SecretEnv != "" {
			add("loop.report: discord uses only the webhook URL; secret_env must be omitted")
		}
		if (r.Format == "slack") != (r.Scheme == "slack-webhook") {
			add("loop.report: slack format requires slack-webhook scheme exclusively")
		}
		if r.Format == "slack" && r.SecretEnv != "" {
			add("loop.report: slack uses only the webhook URL; secret_env must be omitted")
		}
		if r.Format == "ntfy" && r.Scheme != "bearer" {
			add("loop.report: ntfy format requires bearer scheme")
		}
		if r.Format == "sessionpipe" && r.Scheme != "bearer" {
			add("loop.report: sessionpipe format requires bearer scheme")
		}
		if r.Format == "telegram" && r.Scheme != "telegram-bot" {
			add("loop.report: telegram format requires telegram-bot scheme")
		}
		if r.Scheme == "telegram-bot" && r.Format != "telegram" {
			add("loop.report: telegram-bot scheme requires telegram format")
		}
		for _, e := range r.Events {
			if e != "all" && !contains(ReportEvents, e) {
				add("loop.report.events: unknown event %q", e)
			}
		}
	}
	switch l.Routes {
	case "":
	case RoutesStandard:
		if l.Fallbacks != "" {
			add("loop.routes: a loop follows the standard list or has its own loop.fallbacks, not both")
		}
		if l.Adapter != "bb" && l.Adapter != "claude" && l.Adapter != "codex" {
			add("loop.routes: the standard list covers bb, claude and codex loops; give a %s loop its own list", l.Adapter)
		}
	default:
		add("loop.routes must be %q or absent", RoutesStandard)
	}
	for _, kind := range l.RoutesAllow {
		if kind != EnterNewConversation {
			add("loop.routes_allow: the only value is %s", EnterNewConversation)
		}
	}
	if l.RouteProfile != "" && (!l.FollowsStandard() || !nameRE.MatchString(l.RouteProfile)) {
		add("loop.route_profile names a profile in the standard list (lowercase letters, digits, and hyphens) and applies only with loop.routes: %s", RoutesStandard)
	}
	if len(l.RoutesAllow) > 0 && !l.FollowsStandard() {
		add("loop.routes_allow applies only with loop.routes: %s", RoutesStandard)
	}
	if l.Adapter == "cursor" && (l.Cursor == nil || !l.Cursor.ACP()) && (l.HasRouteList() || l.SwitchBack.Enabled) {
		add("Grok Build (formerly Cursor) supports fallbacks and switch-back only with cursor.transport: acp")
	}
	if l.Adapter == "antigravity" && l.Antigravity != nil && (l.HasRouteList() || l.SwitchBack.Enabled) {
		switch {
		case l.Antigravity.Model == "":
			add("antigravity.model is required when an Antigravity loop has fallbacks or switch-back: the model's quota family decides when the route is spent")
		case AntigravityModelFamily(l.Antigravity.Model) == "":
			add("antigravity.model %q has no known quota family (gemini-, claude- or gpt-), so the antigravity probe can never pass for it", l.Antigravity.Model)
		}
		if l.SwitchBack.Enabled && l.Probe.Kind != "antigravity" {
			add("loop.probe.kind must be antigravity for an Antigravity primary: only that probe checks its login, model and quota")
		}
	}
	if l.Adapter == "acp" && (l.HasRouteList() || l.SwitchBack.Enabled) && l.Probe.Kind != "acp" {
		add("loop.probe.kind must be acp for an ACP primary: only that probe checks its login and quota without a model request")
	}
	if ObservedOnly(l.Adapter) {
		if l.HasRouteList() || l.SwitchBack.Enabled {
			add("a sessionpipe target is observed: it cannot have fallbacks, routes or switch-back")
		}
		if l.TimingOn() {
			add("loop.timing is not supported for an observed sessionpipe target")
		}
		if (l.Prompt != "" || l.PromptFile != "") && !l.Agent.WakesObserved() {
			add("a sessionpipe target without sessionpipe.send: wake_only is observed, never woken: looptender sends it nothing, so loop.prompt and loop.prompt_file must not be set")
		}
	}
	if err := validSwitchAt(l.SwitchAt); err != nil {
		add("loop.switch_at %v", err)
	} else if l.SwitchAt != 0 {
		if ObservedOnly(l.Adapter) || l.Adapter == "cursor" || l.Adapter == "antigravity" || l.Adapter == "acp" {
			add("loop.switch_at is not supported for %s loops", l.Adapter)
		} else if !l.HasRouteList() {
			add("loop.switch_at needs loop.fallbacks or loop.routes: standard")
		}
	}
	if h := l.HoldAt; h != nil {
		if math.IsNaN(h.Share) || math.IsInf(h.Share, 0) || h.Share <= 0 || h.Share > 1 {
			add("loop.hold_at.share must be finite and in (0, 1]")
		}
		if h.Window != "" && !holdAtWindowRE.MatchString(h.Window) {
			add("loop.hold_at.window %q must be 1 to 64 letters, digits, '.', '_', ':' or '-'", h.Window)
		}
	}
	if l.SwitchBack.Enabled {
		switch l.Probe.Kind {
		case "claude", "codex":
		case "antigravity":
			if l.Adapter != "antigravity" {
				add("loop.probe.kind antigravity probes only an Antigravity primary")
			}
		case "grok":
			if l.Adapter != "cursor" || l.Cursor == nil || !l.Cursor.ACP() {
				add("loop.probe.kind grok probes only a Grok Build primary with cursor.transport: acp")
			}
		case "acp":
			if l.Adapter != "acp" {
				add("loop.probe.kind acp probes only an ACP primary")
			}
		case "command":
			if len(l.Probe.Command) == 0 {
				add("loop.probe.command is required for a command probe")
			}
		case "":
			add("loop.switch_back needs a way to probe the primary: set loop.provider to claude-code, codex, antigravity, acp or cursor (with cursor.transport: acp), or set loop.probe")
		default:
			add("loop.probe.kind must be claude, codex, antigravity, grok, acp, or command")
		}
		if !l.HasRouteList() {
			add("loop.switch_back needs loop.fallbacks; without fallbacks the loop never leaves the primary")
		}
		if sb := l.SwitchBack; sb.RetryMax.Duration < sb.RetryEvery.Duration {
			add("loop.switch_back.retry_max must be at least retry_every")
		}
		if l.SwitchBack.MaxProbesPerDay < 0 {
			add("loop.switch_back.max_probes_per_day must be 1 or more")
		}
	}
	if l.TimingOn() {
		tm := l.Timing
		if l.Adapter == "cursor" {
			add("loop.timing is not supported for Grok Build (formerly Cursor) loops")
		}
		if l.Adapter == "antigravity" {
			add("loop.timing is not supported for Antigravity loops")
		}
		if l.Adapter == "acp" {
			add("loop.timing is not supported for ACP loops")
		}
		switch l.Probe.Kind {
		case "claude", "codex":
		case "command":
			if len(l.Probe.Command) == 0 {
				add("loop.probe.command is required for a command probe")
			}
		case "":
			add("loop.timing needs a way to probe the first route: set loop.provider to claude-code or codex, or set loop.probe")
		default:
			add("loop.probe.kind must be claude, codex, or command")
		}
		if !l.HasRouteList() {
			add("loop.timing needs loop.fallbacks or loop.routes: standard: that list's probe policy (daily_cap, timeout) applies to the first route's timing probes")
		}
		if len(tm.Windows) == 0 {
			add("loop.timing.windows must name at least one usage window, for example seven_day")
		}
		seen := map[string]bool{}
		for _, k := range tm.Windows {
			if !windowKeyRE.MatchString(k) {
				add("loop.timing.windows: %q is not a window key (letters, digits, '_', '-' and '.', at most 64)", k)
			} else if seen[k] {
				add("loop.timing.windows: %q is listed twice", k)
			}
			seen[k] = true
		}
		if d := tm.NearReset.Duration; d < time.Minute || d > 7*24*time.Hour {
			add("loop.timing.near_reset must be between 1m and 168h")
		}
		if d := tm.ProbeEvery.Duration; d < time.Hour {
			add("loop.timing.probe_every must be at least 1h")
		}
		if v := tm.UnusedAtLeast; math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v >= 1 {
			add("loop.timing.unused_at_least must be above 0 and below 1")
		}
		if v := tm.DownAt; math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v > 1 {
			add("loop.timing.down_at must be above 0 and at most 1")
		}
		if d := tm.MinOnStep.Duration; d < time.Minute || d > 7*24*time.Hour {
			add("loop.timing.min_on_step must be between 1m and 168h")
		}
		if err := ValidTimingReserve(tm.Reserve); err != nil {
			add("loop.timing.reserve %v", err)
		}
		if len(tm.Steps) > 0 {
			seen := map[string]bool{}
			for _, id := range tm.Steps {
				if seen[id] {
					add("loop.timing.steps: %q is listed twice", id)
				}
				seen[id] = true
			}
			if !seen["primary"] {
				add("loop.timing.steps must include primary, the loop's first route")
			}
			if !seen[tm.Ceiling] {
				add("loop.timing.ceiling %q is not one of loop.timing.steps", tm.Ceiling)
			} else if tm.StepIndex(tm.Ceiling) < tm.StepIndex("primary") {
				add("loop.timing.ceiling %q is below primary", tm.Ceiling)
			}
		} else if tm.Ceiling != "" {
			add("loop.timing.ceiling needs loop.timing.steps")
		}
	}
	errs = append(errs, l.contextWindowErrors()...)
	switch l.Network.Check {
	case "on", "off":
	default:
		add("loop.network.check must be on or off")
	}
	if l.Network.URL != "" && len(l.Network.Command) > 0 {
		add("loop.network: set url or command, not both")
	}
	if raw := l.Network.URL; raw != "" {
		if u, err := url.Parse(raw); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			add("loop.network.url must be an http or https URL with a host")
		}
	}
	if c := l.Network.Command; len(c) > 0 && strings.TrimSpace(c[0]) == "" {
		add("loop.network.command must name a program")
	}
	if d := l.Network.VerifyAfter.Duration; d < time.Minute {
		add("loop.network.verify_after must be at least 1m")
	}
	if d := l.Network.Timeout.Duration; d < time.Second || d > 30*time.Second {
		add("loop.network.timeout must be between 1s and 30s")
	}
	if y := l.Yield; y != nil && len(y.BusyCommand) == 0 {
		add("loop.yield.busy_command is required when yield is set")
	}
	return errors.Join(errs...)
}

var ErrorClasses = []string{"none", "rate_limit", "auth", "restricted", "refused", "overloaded", "network", "unknown"}

func DeclinedCode(code string) string { return string(decide.DeclinedCode(code)) }

func DeclinedClass(class string) bool { return class == "restricted" || class == "refused" }

func ValidErrorClass(s string) bool { return contains(ErrorClasses, s) }

func contains(list []string, s string) bool {
	for _, c := range list {
		if c == s {
			return true
		}
	}
	return false
}

func (l Loop) PromptText() (string, error) {
	if l.PromptFile == "" {
		return l.Prompt, nil
	}
	raw, err := ReadPromptFile(l.PromptFile)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func (l Loop) HandoffText() (string, error) {
	if l.HandoffFile == "" {
		return "", nil
	}
	if _, err := os.Stat(l.HandoffFile); errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return readNonEmpty(l.HandoffFile)
}

func (r *Report) ReportsEvent(event string) bool {
	if r == nil {
		return false
	}
	return contains(r.Events, "all") || contains(r.Events, event)
}

func readNonEmpty(path string) (string, error) {
	b, err := snapfile.ReadRegular(path, MaxFileBytes)
	if err != nil {
		return "", err
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	return s, nil
}

func resolveExec(base, p string) string {
	if p == "" || filepath.IsAbs(p) || strings.HasPrefix(p, "~/") || !strings.ContainsAny(p, `/\`) {
		if strings.HasPrefix(p, "~/") {
			return resolve(base, p)
		}
		return p
	}
	return resolve(base, p)
}

func resolveArgv(base string, argv []string) {
	if len(argv) > 0 {
		argv[0] = resolveExec(base, argv[0])
	}
}

func ResolvePath(base, p string) string { return resolve(base, p) }

func resolve(base, p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[2:])
		}
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(base, p)
}

const DefaultRefusalAskAfter = 10

type RefusalRules struct {
	AskAfter *int `yaml:"ask_after,omitempty"`
}

func (r RefusalRules) AskAfterCount() int {
	if r.AskAfter == nil {
		return DefaultRefusalAskAfter
	}
	return *r.AskAfter
}

func ValidLoopName(name string) bool { return nameRE.MatchString(name) }

func ValidRouteID(id string) bool { return nameRE.MatchString(id) }

func (r Report) LabelsDevice() bool {
	switch r.Format {
	case "ntfy", "slack", "discord", "pushover", "bb-push":
		return true
	}
	return false
}
