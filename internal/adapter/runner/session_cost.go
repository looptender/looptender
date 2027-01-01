package runner

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/winbatch"
)

const sessionCostFile = "session-cost.json"

type ModelCost struct {
	USD   float64 `json:"estimatedUsd"`
	Basis string  `json:"basis,omitempty"`
}

type sessionCost struct {
	Turn    string               `json:"turn"`
	New     bool                 `json:"newSession,omitempty"`
	Version string               `json:"version,omitempty"`
	Device  string               `json:"device,omitempty"`
	Session string               `json:"session,omitempty"`
	USD     float64              `json:"estimatedUsd"`
	Tokens  float64              `json:"tokens"`
	Models  map[string]ModelCost `json:"models,omitempty"`
}

func (c sessionCost) turnCost(r Reading, checked []string) (cost *float64, basis, counted string) {
	if r.CostUSD == nil || r.NoUsage != "" {
		return nil, "", ""
	}
	full := func(counted string) (*float64, string, string) {
		return r.CostUSD, priceBasis(*r.CostUSD, r.Models, nil, c.Models), counted
	}
	if r.CapCrossedAtOnce && !c.New && (*r.CostUSD <= c.USD || r.SessionTokens <= c.Tokens) {
		return full(decide.CountedTotalNotConfirmed)
	}
	switch {
	case c.New:
		return full(decide.CountedFirstTurn)
	case c.Session == "" || c.Session != r.Session:
		return full(decide.CountedTotalNotConfirmed)
	case c.Device == deviceFailed:
		return full(decide.CountedVersionFailed)
	case c.Device == deviceUnreadable, !slices.Contains(checked, c.Version) && c.Device != devicePassed:
		return full(decide.CountedVersionNotChecked)
	case !c.continuedBy(r):
		return full(decide.CountedTotalNotConfirmed)
	}
	own := *r.CostUSD - c.USD
	counted = decide.CountedDifference
	if !slices.Contains(checked, c.Version) {
		counted = decide.CountedDifferenceOnDevice
	}
	return &own, priceBasis(own, r.Models, c.Models, c.Models), counted
}

func (c sessionCost) continuedBy(r Reading) bool {
	if c.New || c.Session == "" || c.Tokens <= 0 || *r.CostUSD < c.USD {
		return false
	}
	if r.CapCrossedAtOnce && (*r.CostUSD <= c.USD || r.SessionTokens <= c.Tokens) {
		return false
	}
	return r.SessionTokens >= c.Tokens+r.TurnTokens
}

func (c sessionCost) ledgerCost(r Reading) *float64 {
	if r.CostUSD == nil || r.NoUsage != "" {
		return nil
	}
	if !c.continuedBy(r) {
		return r.CostUSD
	}
	own := *r.CostUSD - c.USD
	return &own
}

const (
	devicePassed     = "passed"
	deviceFailed     = "failed"
	deviceUnreadable = "unreadable"
)

func (h *Headless) deviceRecord(version string) string {
	if h.underCheck {
		return devicePassed
	}
	path, err := config.ClaudeVersionsPath()
	if err != nil {
		return deviceUnreadable
	}
	known, err := config.LoadClaudeVersions(path)
	if err != nil {
		return deviceUnreadable
	}
	if len(known.Programs) == 0 {
		return ""
	}
	sum, err := fileSHA256(h.program())
	if err != nil {
		return deviceUnreadable
	}
	switch p, ok := known.Find(sum); {
	case ok && !p.Passed:
		return deviceFailed
	case ok && p.Counts() && p.Version == version:
		return devicePassed
	}
	return ""
}

func (h *Headless) program() string {
	cli := h.set.CLI
	if filepath.IsAbs(cli) {
		return cli
	}
	if filepath.Base(cli) != cli {
		return filepath.Join(h.set.Workdir, cli)
	}
	path, ok := h.set.Env["PATH"]
	if !ok {
		path = os.Getenv("PATH")
	}
	for _, dir := range filepath.SplitList(path) {
		if found, err := exec.LookPath(filepath.Join(dir, cli)); err == nil && filepath.IsAbs(found) {
			return found
		}
	}
	return ""
}

const unexplainedUSD = 1e-6

func priceBasis(cost float64, models, before, known map[string]ModelCost) string {
	if models == nil {
		return decide.PriceNotReported
	}
	current := false
	for _, m := range models {
		current = current || m.Basis != ""
	}
	basis, explained := decide.PriceListed, 0.0
	for name, m := range models {
		earlier, seen := before[name]
		grown := m.USD - earlier.USD
		if grown <= 0 && m.Basis != decide.PriceGuessed && seen && (current || cost > 0) {
			continue
		}
		explained += max(grown, 0)
		switch rememberedBasis(m.Basis, known[name].Basis) {
		case decide.PriceGuessed:
			return decide.PriceGuessed
		case decide.PriceListed:
		default:
			basis = decide.PriceNotReported
		}
	}
	if cost > explained+unexplainedUSD {
		return decide.PriceNotReported
	}
	return basis
}

func rememberedBasis(now, before string) string {
	if now == "" || before == decide.PriceGuessed {
		return before
	}
	return now
}

func (d Dir) sessionCosts() []sessionCost {
	b, err := snapshot.ReadRecord(d.path(sessionCostFile))
	var kept []sessionCost
	if err != nil || json.Unmarshal(b, &kept) != nil {
		return nil
	}
	return kept
}

func (d Dir) sessionCostBefore(st Status) sessionCost {
	for _, c := range d.sessionCosts() {
		if c.Turn != "" && c.Turn == st.Record.StopKey && c.USD >= 0 {
			return c
		}
	}
	return sessionCost{}
}

func (h *Headless) sessionCostForNext(ctx context.Context, st Status, session, key string) sessionCost {
	if session == "" {
		return sessionCost{Turn: key, New: true}
	}
	next := h.dir.sessionCostBefore(st)
	if st.Phase == Finished {
		if r := h.spec.Read(st); r.CostUSD != nil && r.NoUsage == "" {
			models := map[string]ModelCost{}
			for name, m := range r.Models {
				m.Basis = rememberedBasis(m.Basis, next.Models[name].Basis)
				models[name] = m
			}
			next = sessionCost{Session: r.Session, USD: *r.CostUSD, Tokens: r.SessionTokens, Models: models}
		}
	}
	next.Turn, next.New, next.Version, next.Device = key, false, "", ""
	if h.capped {
		next.Version = h.version(ctx)
		next.Device = h.deviceRecord(next.Version)
	}
	return next
}

func (d Dir) keepSessionCost(st Status, next sessionCost) {
	var kept []sessionCost
	if before := d.sessionCostBefore(st); before.Turn != "" {
		kept = append(kept, before)
	}
	if b, err := json.Marshal(append(kept, next)); err == nil {
		_ = snapshot.WriteFileAtomic(d.path(sessionCostFile), append(b, '\n'), 0o600, false)
	}
}

var cliVersion = regexp.MustCompile(`^([0-9]+\.[0-9]+\.[0-9]+) \(Claude Code\)\s*$`)

func (h *Headless) version(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, h.set.CLI, "--version")
	cmd.Dir = h.set.Workdir
	for _, kv := range envvar.WithoutSupervisorSession(os.Environ()) {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.ContainsFunc(h.set.Unset, func(n string) bool { return strings.EqualFold(n, name) }) {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, envList(h.set.Env)...)
	cmd.WaitDelay = time.Second
	out := &boundedBuffer{limit: 128}
	cmd.Stdout = out
	winbatch.Quote(cmd)
	if err := cmd.Run(); err != nil || out.over {
		return ""
	}
	m := cliVersion.FindStringSubmatch(out.buf.String())
	if m == nil {
		return ""
	}
	return m[1]
}
