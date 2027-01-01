package config

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"time"

	snapfile "github.com/looptender/looptender/internal/snapshot"
	"gopkg.in/yaml.v3"
)

type Fallbacks struct {
	Version    int         `yaml:"version"`
	Redundancy Redundancy  `yaml:"redundancy"`
	Probe      ProbePolicy `yaml:"probe"`
	Candidates []Candidate `yaml:"candidates"`
	source     sourceSnapshot
}

type Redundancy struct {
	MinHealthy int    `yaml:"min_healthy,omitempty"`
	Span       string `yaml:"span,omitempty"`
}

type ProbePolicy struct {
	Every    Duration `yaml:"every,omitempty"`
	TTL      Duration `yaml:"ttl,omitempty"`
	DailyCap int      `yaml:"daily_cap,omitempty"`
	Timeout  Duration `yaml:"timeout,omitempty"`
	Disabled bool     `yaml:"scheduled_disabled,omitempty"`
}

type Candidate struct {
	Lanes    string `yaml:"lanes,omitempty"`
	ID       string `yaml:"id"`
	Agent    `yaml:",inline"`
	Probe    Probe   `yaml:"probe"`
	SwitchAt float64 `yaml:"switch_at,omitempty"`
	Disabled bool    `yaml:"disabled,omitempty"`
}

func validSwitchAt(v float64) error {
	if v == 0 {
		return nil
	}
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
		return errors.New("must be above 0 and at most 1 (a share of a quota window; 0 disables it)")
	}
	return nil
}

type Probe struct {
	Kind      string            `yaml:"kind,omitempty"`
	Model     string            `yaml:"model,omitempty"`
	Command   []string          `yaml:"command,omitempty"`
	ExitCodes map[int]string    `yaml:"exit_codes,omitempty"`
	CLI       string            `yaml:"cli,omitempty"`
	Workdir   string            `yaml:"workdir,omitempty"`
	Env       map[string]string `yaml:"env,omitempty"`
}

const (
	DefaultMinHealthy   = 1
	DefaultProbeEvery   = 4 * time.Hour
	DefaultProbeTTL     = 6 * time.Hour
	DefaultProbeCap     = 6
	DefaultProbeTimeout = 90 * time.Second
)

func LoadFallbacks(path string) (*Fallbacks, error) {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	raw, err := snapfile.ReadRegular(path, MaxFileBytes)
	if err != nil {
		return nil, err
	}
	return parseResolvedFallbacks(path, raw)
}

func parseResolvedFallbacks(path string, raw []byte) (*Fallbacks, error) {
	fb, err := ParseFallbacks(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	fb.source = snapshot(path, raw)
	base := filepath.Dir(path)
	for i := range fb.Candidates {
		c := &fb.Candidates[i]
		c.Agent.resolvePaths(base)
		if c.Probe.Workdir != "" {
			c.Probe.Workdir = resolve(base, c.Probe.Workdir)
		}
		c.Probe.CLI = resolveExec(base, c.Probe.CLI)
		resolveArgv(base, c.Probe.Command)
	}
	return fb, nil
}

func ParseFallbacks(raw []byte) (*Fallbacks, error) {
	if err := checkAntigravityModes(raw); err != nil {
		return nil, err
	}
	var fb Fallbacks
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&fb); err != nil {
		return nil, err
	}
	fb.applyDefaults()
	if err := fb.Validate(); err != nil {
		return nil, err
	}
	return &fb, nil
}

func (f *Fallbacks) applyDefaults() {
	if f.Redundancy.MinHealthy == 0 {
		f.Redundancy.MinHealthy = DefaultMinHealthy
	}
	if f.Redundancy.Span == "" {
		f.Redundancy.Span = "provider"
	}
	setDur(&f.Probe.Every, DefaultProbeEvery)
	setDur(&f.Probe.TTL, DefaultProbeTTL)
	setDur(&f.Probe.Timeout, DefaultProbeTimeout)
	if f.Probe.DailyCap == 0 {
		f.Probe.DailyCap = DefaultProbeCap
	}
	for i := range f.Candidates {
		c := &f.Candidates[i]
		c.Agent.applyDefaults()
		if c.Probe.Kind == "" {
			switch {
			case c.Adapter == "acp":
				c.Probe.Kind = "acp"
			case c.Provider == "claude-code":
				c.Probe.Kind = "claude"
			case c.Provider == "codex":
				c.Probe.Kind = "codex"
			case c.Provider == "antigravity":
				c.Probe.Kind = "antigravity"
			case c.Provider == "cursor":
				if c.Cursor != nil && c.Cursor.ACP() {
					c.Probe.Kind = "grok"
				}
			}
			if c.Adapter == CustomAdapter && c.Custom != nil && c.Custom.Definition.Probe != nil {
				c.Probe.Kind = CustomAdapter
			}
		}
	}
}

func (f *Fallbacks) Validate() error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	if f.Version != 1 {
		add("version must be 1")
	}
	if f.Redundancy.MinHealthy < 0 {
		add("redundancy.min_healthy must not be negative")
	}
	switch f.Redundancy.Span {
	case "provider", "group", "none":
	default:
		add("redundancy.span must be provider, group, or none")
	}
	if f.Probe.TTL.Duration < f.Probe.Every.Duration && !f.Probe.Disabled {
		add("probe.ttl must be at least probe.every, or scheduled probes can never keep a candidate healthy")
	}
	if f.Probe.DailyCap < 0 {
		add("probe.daily_cap must not be negative")
	}
	if len(f.Candidates) == 0 {
		add("candidates must list at least one fallback")
	}
	seen := map[string]bool{}
	for i, c := range f.Candidates {
		where := fmt.Sprintf("candidates[%d].", i)
		if !nameRE.MatchString(c.ID) {
			add("%sid must be lowercase letters, digits, and hyphens", where)
		} else if c.ID == "primary" {
			add("%sid \"primary\" is reserved", where)
		} else if seen[c.ID] {
			add("%sid %q is repeated", where, c.ID)
		}
		seen[c.ID] = true
		if !validLanes(c.Lanes) && c.Lanes != LanesNewProvider || c.Lanes != "" && c.Adapter != "claude" && c.Adapter != "codex" {
			add("%slanes must be stay, same or new-provider on a headless Claude Code or Codex step", where)
		}
		if c.Lanes == LanesNewProvider && (c.Effort() == "" || !c.EffortReadable() || !slices.Contains(RouteEfforts(c.Provider), c.Effort())) {
			add("%slanes: new-provider needs the step's own effort", where)
		}
		if (c.Lanes == LanesSame || c.Lanes == LanesNewProvider) && (c.Model() == "" || c.BillingBasis().API()) {
			add("%slanes: %s needs a subscription model", where, c.Lanes)
		}
		if c.Provider == "" {
			add("%sprovider is required (for example claude-code or codex); redundancy counts by it", where)
		}
		if err := validSwitchAt(c.SwitchAt); err != nil {
			add("%sswitch_at %v", where, err)
		}
		errs = append(errs, c.Agent.validate(where)...)
		keyShapedEnv(c, where, add)
		if c.Adapter == "cursor" && (c.Cursor == nil || !c.Cursor.ACP()) {
			add("%sa Grok Build (formerly Cursor) fallback candidate needs cursor.transport: acp; print mode has no failure classes or model-free probe", where)
		}
		if c.Adapter == "antigravity" && c.Antigravity != nil {
			switch {
			case c.Antigravity.Model == "":
				add("%santigravity.model is required for an Antigravity candidate: the model's quota family decides whether it has room", where)
			case AntigravityModelFamily(c.Antigravity.Model) == "":
				add("%santigravity.model %q has no known quota family (gemini-, claude- or gpt-), so the antigravity probe can never pass for it", where, c.Antigravity.Model)
			}
			if c.Probe.Kind != "antigravity" {
				add("%sprobe.kind must be antigravity for an Antigravity candidate: only that probe checks its login, model and quota", where)
			}
		}
		if c.Adapter == "acp" && c.Probe.Kind != "acp" {
			add("%sprobe.kind must be acp for an ACP candidate: only that probe checks its login and quota without a model request", where)
		}
		if ObservedOnly(c.Adapter) {
			add("%sa sessionpipe target is observed, never woken, so it cannot be a fallback candidate", where)
		}
		switch c.Probe.Kind {
		case "claude", "codex":
		case "antigravity":
			if c.Adapter != "antigravity" {
				add("%sprobe.kind antigravity probes only an Antigravity candidate", where)
			}
		case "grok":
			if c.Adapter != "cursor" || c.Cursor == nil || !c.Cursor.ACP() {
				add("%sprobe.kind grok probes only a Grok Build candidate with cursor.transport: acp", where)
			}
		case "acp":
			if c.Adapter != "acp" {
				add("%sprobe.kind acp probes only an ACP candidate", where)
			}
		case CustomAdapter:
			switch {
			case c.Adapter != CustomAdapter || c.Custom == nil || c.Custom.Definition.Probe == nil:
				add("%sprobe.kind custom needs a custom agent whose definition has a probe", where)
			case c.Probe.CLI != "" || len(c.Probe.Command) != 0:
				add("%sprobe.cli and probe.command are not used with probe.kind custom; the definition's probe says what runs", where)
			}
		case "command":
			if len(c.Probe.Command) == 0 {
				add("%sprobe.command is required for a command probe", where)
			}
			for code, class := range c.Probe.ExitCodes {
				if !ValidErrorClass(class) {
					add("%sprobe.exit_codes[%d]: unknown error class %q", where, code, class)
				}
			}
		case "":
			add("%sprobe.kind is required for provider %q (claude, codex, antigravity, grok, acp, custom, or command)", where, c.Provider)
		default:
			add("%sprobe.kind must be claude, codex, antigravity, grok, acp, custom, or command", where)
		}
	}
	return errors.Join(errs...)
}

func (f *Fallbacks) Find(id string) (Candidate, bool) {
	if f == nil {
		return Candidate{}, false
	}
	for _, c := range f.Candidates {
		if c.ID == id {
			return c, true
		}
	}
	return Candidate{}, false
}

func (l Loop) PrimaryCandidate() Candidate {
	return Candidate{ID: "primary", Agent: l.Agent, Probe: l.Probe, SwitchAt: l.SwitchAt}
}

func (c Candidate) ProbeModel(exact bool) string {
	if exact || c.Probe.Model == "" {
		return c.Model()
	}
	return c.Probe.Model
}

func (c Candidate) ProbeWorkdir() string {
	switch {
	case c.Probe.Workdir != "":
		return c.Probe.Workdir
	case c.Claude != nil:
		return c.Claude.Workdir
	case c.Codex != nil:
		return c.Codex.Workdir
	case c.Custom != nil:
		return c.Custom.Workdir
	case c.Antigravity != nil:
		return c.Antigravity.Workdir
	case c.Cursor != nil:
		return c.Cursor.Workdir
	case c.ACP != nil:
		return c.ACP.Workdir
	}
	return ""
}

func (c Candidate) ProbeCLI() string {
	switch {
	case c.Probe.CLI != "":
		return c.Probe.CLI
	case c.Claude != nil && c.Probe.Kind == "claude":
		return c.Claude.CLI
	case c.Codex != nil && c.Probe.Kind == "codex":
		return c.Codex.CLI
	case c.Antigravity != nil && c.Probe.Kind == "antigravity":
		return c.Antigravity.CLI
	case c.Cursor != nil && c.Probe.Kind == "grok":
		return c.Cursor.CLI
	}
	return ""
}

func (c Candidate) ProbeEnv() map[string]string {
	env := make(map[string]string)
	var inherited map[string]string
	switch c.Adapter {
	case "claude":
		if c.Claude != nil {
			inherited = c.Claude.Env
		}
	case "codex":
		if c.Codex != nil {
			inherited = c.Codex.Env
		}
	case CustomAdapter:
		if c.Custom != nil {
			inherited = c.Custom.Env
		}
	case "antigravity":
		if c.Antigravity != nil {
			inherited = c.Antigravity.Env
		}
	case "cursor":
		if c.Cursor != nil {
			inherited = c.Cursor.Env
		}
	case "acp":
		if c.ACP != nil {
			inherited = c.ACP.Env
		}
	}
	for k, v := range inherited {
		env[k] = v
	}
	for k, v := range c.Probe.Env {
		env[k] = v
	}
	return env
}

func (f *Fallbacks) MovesNativeLanes() bool {
	if f != nil {
		for _, c := range f.Candidates {
			if !c.Disabled && c.Lanes == LanesSame && (c.Adapter == "claude" || c.Adapter == "codex") && c.Model() != "" && !c.BillingBasis().API() {
				return true
			}
		}
	}
	return false
}

func (f *Fallbacks) AllowsNativeMoves() bool {
	if f != nil {
		for _, c := range f.Candidates {
			if !c.Disabled && c.Lanes == LanesNewProvider {
				return true
			}
		}
	}
	return f.MovesNativeLanes()
}
