package nativelane

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

const MaxMovesPerCheck = 5

type PendingMove struct {
	FromSession string    `json:"fromSession,omitempty"`
	Turn        time.Time `json:"turn"`
	To          string    `json:"to"`
	Settings    string    `json:"settings"`
}

type Limit struct {
	Scope     string     `json:"scope,omitempty"`
	Final     bool       `json:"final,omitempty"`
	Model     string     `json:"model,omitempty"`
	Archive   string     `json:"archive,omitempty"`
	Turn      time.Time  `json:"turn"`
	Families  []string   `json:"families,omitempty"`
	ResetsAt  *time.Time `json:"resetsAt,omitempty"`
	AllModels bool       `json:"allModels,omitempty"`
}

type ProviderChange struct {
	FromAdapter string `json:"fromAdapter"`
	FromLogin   string `json:"fromLogin"`
	FromSession string `json:"fromSession"`
	AllModels   bool   `json:"allModels,omitempty"`
}

func (l Lane) ProviderChange() *ProviderChange {
	if len(l.Moves) == 0 {
		return nil
	}
	return l.Moves[len(l.Moves)-1].Provider
}

func (l Lane) currentTurn(dir string) string {
	if l.ProviderChange() != nil {
		return filepath.Join(LaneDir(dir, l.ID), "provider-turn")
	}
	return TurnDir(dir, l.ID)
}

type Move struct {
	Provider  *ProviderChange `json:"provider,omitempty"`
	Archive   string          `json:"archive,omitempty"`
	ToModel   string          `json:"toModel"`
	Started   bool            `json:"started,omitempty"`
	Told      bool            `json:"told,omitempty"`
	Turn      time.Time       `json:"turn"`
	Families  []string        `json:"families,omitempty"`
	FromModel string          `json:"fromModel"`
	From      string          `json:"from"`
	To        string          `json:"to"`
	At        time.Time       `json:"at"`
	ResetsAt  *time.Time      `json:"resetsAt,omitempty"`
	Effort    string          `json:"effort"`
}

func (l Lane) lastStart() time.Time {
	if len(l.Moves) == 0 {
		return l.SpawnedAt
	}
	return l.Moves[len(l.Moves)-1].At
}

func (l Lane) validMoves() bool {
	if !l.validProviderRule() {
		return false
	}
	if l.MoveLogin != "" || l.MoveSettings != "" {
		login, err := hex.DecodeString(l.MoveLogin)
		if err != nil || len(login) != sha256.Size {
			return false
		}
	}
	if l.Limit != nil && l.Limit.Scope != "" {
		if l.Adapter != "claude" || l.MoveSettings == "" || l.Limit.Model == "" || !l.Limit.AllModels || len(l.Limit.Families) != 0 || l.Limit.Scope != ScopePending && l.Limit.Scope != ScopeRetry && l.Limit.Scope != ScopeSpent || l.Limit.Scope == ScopePending && l.PendingMove != nil && l.PendingMove.FromSession == "" {
			return false
		}
	}
	if l.MoveSettings == "" && l.Limit == nil {
		return len(l.Moves) == 0 && l.PendingMove == nil
	}
	if l.Limit != nil && (l.Limit.Archive != "" && l.Limit.Archive != archiveName(len(l.Moves)) || l.Limit.Final && l.PendingMove != nil) {
		return false
	}
	digest, err := hex.DecodeString(l.MoveSettings)
	if l.MoveSettings != "" && (err != nil || len(digest) != sha256.Size || l.LaneRepository()) || l.SpawnedAt.IsZero() || l.Route == "" || l.Backend != BackendHeadless || l.MoveSettings != "" && l.SessionHome != SessionHomeRoute && l.SessionHome != SessionHomeDefault {
		return false
	}
	if l.Limit != nil && (!validFamilies(l.Limit.Families, l.Limit.Model) || l.State != Errored || l.ErrorClass != string(decide.ErrRateLimit) || l.SettledAt == nil || !l.freshTurn(l.Limit.Turn) || l.SettledAt.Before(l.Limit.Turn) || l.SessionID == "") {
		return false
	}
	if l.MoveSettings == "" {
		return l.Limit.Final && l.Limit.Archive == "" && l.PendingMove == nil && len(l.Moves) == 0
	}
	if pending := l.PendingMove; pending != nil {
		sum, err := hex.DecodeString(pending.Settings)
		if err != nil || len(sum) != sha256.Size || l.Limit == nil || !pending.Turn.Equal(l.Limit.Turn) || pending.To == "" || l.Tried(pending.To) {
			return false
		}
	}
	if len(l.Moves) > 0 {
		if l.SessionID == "" && l.ProviderChange() == nil || l.State != Running && l.State != Unknown && !l.Finished() {
			return false
		}
		if !l.Finished() && (l.SettledAt != nil || l.ErrorClass != "" || l.Outcome != "" || l.AnnouncedAt != nil || l.NoticeAttempts != 0) {
			return false
		}
		if l.Finished() && (l.SettledAt == nil || l.SettledAt.Before(l.lastStart())) {
			return false
		}
	}
	levels := config.RouteEfforts(RouteProvider(config.Agent{Adapter: l.Adapter}))
	seen := map[string]bool{}
	route := l.Route
	for i := len(l.Moves) - 1; i >= 0; i-- {
		m := l.Moves[i]
		if m.Archive != "" && m.Archive != archiveName(i) || decide.SameModel(m.FromModel, m.ToModel) || !state.PlainModelName(m.ToModel) || !state.PlainModelName(m.FromModel) || m.Told && !m.Started || m.Started != (i < len(l.Moves)-1 || l.State != Unknown) {
			return false
		}
		if !validFamilies(m.Families, m.FromModel) || m.FromModel == "" || m.From == "" || m.To == "" || m.To != route || seen[route] || !slices.Contains(levels, m.Effort) {
			return false
		}
		if m.Turn.Before(l.SpawnedAt) || m.At.Before(m.Turn) || m.ResetsAt != nil && !m.ResetsAt.After(m.At) {
			return false
		}
		if p := m.Provider; p != nil {
			if i != len(l.Moves)-1 || l.ProviderRule == nil || l.ProviderRule.Steps[m.To] == "" || l.PendingMove != nil || l.Limit != nil && !l.Limit.Final ||
				!validRuleDigest(p.FromLogin) || !sessionIDPattern.MatchString(p.FromSession) || !l.Finished() && l.SessionID != "" ||
				!(p.FromAdapter == "claude" && l.Adapter == "codex" || p.FromAdapter == "codex" && l.Adapter == "claude") {
				return false
			}
			levels = config.RouteEfforts(RouteProvider(config.Agent{Adapter: p.FromAdapter}))
		}
		if i > 0 {
			prior := l.Moves[i-1]
			if m.FromModel != prior.ToModel || !m.Turn.After(prior.Turn) || m.Turn.Before(prior.At) || m.Provider == nil && decide.EffortRaised(prior.Effort, m.Effort) {
				return false
			}
		}
		seen[route] = true
		route = m.From
	}
	return !seen[route]
}

func (l Lane) Tried(route string) bool {
	return l.Route == route || slices.ContainsFunc(l.Moves, func(m Move) bool { return m.From == route })
}

func (f File) CanMove(l Lane, now time.Time, moved int) bool {
	return f.canMove(l, now, moved, false)
}

func (f File) canMove(l Lane, now time.Time, moved int, otherProvider bool) bool {
	if !f.Enabled || ValidCaps(f.MaxActive, f.MaxPerDay) != nil || moved < 0 || moved >= MaxMovesPerCheck || ActiveOrUnknown(f) >= f.MaxActive || SpawnedSince(f, now.Add(-24*time.Hour)) >= f.MaxPerDay {
		return false
	}
	return l.ProviderChange() == nil && l.validMoves() && l.Backend == BackendHeadless && l.State == Errored && l.ErrorClass == string(decide.ErrRateLimit) &&
		l.Limit != nil && !l.Limit.Final && (otherProvider || !l.Limit.AllModels) && (l.Limit.ResetsAt == nil || l.Limit.ResetsAt.After(now)) &&
		l.SettledAt != nil && !l.SettledAt.After(now) && l.AnnouncedAt == nil && l.NoticeAttempts == 0 &&
		l.MoveSettings != "" && !l.LaneRepository() && sessionIDPattern.MatchString(l.SessionID) &&
		(l.SessionHome == SessionHomeDefault || l.SessionHome == SessionHomeRoute)
}

type MovePlan struct {
	fromUsage bool
	Lane      Lane
	Agent     config.Agent
}

func (f File) PlanMove(l Lane, from config.Agent, to Request, setting string, now time.Time, moved int) (MovePlan, bool) {
	if l.ProviderRule != nil && !l.ProviderRule.SameLogin || l.PendingMove != nil && l.PendingMove.FromSession != "" {
		return MovePlan{}, false
	}
	fromUsage := l.Limit != nil && l.Limit.Scope != ""
	l = to.ClaudeScope.Apply(l, now)
	if l.Limit != nil && l.Limit.Model != "" && from.Model() != l.Limit.Model || setting != config.LanesSame || !f.CanMove(l, now, moved) || to.Route == "" || l.Tried(to.Route) ||
		l.Loop != to.Loop || l.ID != to.ID || l.Worktree != filepath.Join(LaneDir(to.StateDir, l.ID), worktreeName) ||
		l.Adapter != from.Adapter || from.Adapter != to.Agent.Adapter || from.Account != to.Agent.Account ||
		from.Provider != "" && from.Provider != RouteProvider(from) || from.BillingBasis().API() || to.Agent.BillingBasis().API() || !state.PlainModelName(from.Model()) || !state.PlainModelName(to.Agent.Model()) ||
		decide.SameModel(from.Model(), to.Agent.Model()) || CheckRoute(from, f.Provider()) != nil || CheckRoute(to.Agent, f.Provider()) != nil {
		return MovePlan{}, false
	}
	handoff := HandoffPath(to.StateDir, l.ID)
	old, err := LaneAgentWith(from, l.Worktree, handoff, l.ID, to.OwnFolders)
	if err != nil || MoveLogin(old) != l.MoveLogin || moveSettings(old) != l.MoveSettings {
		return MovePlan{}, false
	}
	next, err := LaneAgentWith(to.Agent, l.Worktree, handoff, l.ID, to.OwnFolders)
	if err != nil {
		return MovePlan{}, false
	}
	settings := moveSettings(next)
	if settings == "" || MoveLogin(next) != l.MoveLogin || l.Limit.Covers(next.Model()) || l.PendingMove != nil && (l.PendingMove.To != to.Route || l.PendingMove.Settings != settings) {
		return MovePlan{}, false
	}
	effort := old.Effort()
	if len(l.Moves) > 0 {
		prior := l.Moves[len(l.Moves)-1]
		if prior.ToModel != old.Model() {
			return MovePlan{}, false
		}
		effort = prior.Effort
	}
	levels := config.RouteEfforts(f.Provider())
	if !slices.Contains(levels, effort) || !old.EffortReadable() || !next.EffortReadable() || next.Effort() != "" && !slices.Contains(levels, next.Effort()) {
		return MovePlan{}, false
	}
	effort = decide.LaneEffort(effort, next.Effort())
	next, ok := next.WithEffort(effort)
	if !ok || !compatibleSettings(old, next) {
		return MovePlan{}, false
	}
	to.Agent = next
	if checkBounds(to) != nil {
		return MovePlan{}, false
	}
	m := Move{Archive: l.Limit.Archive, ToModel: next.Model(), Turn: l.Limit.Turn, Families: slices.Clone(l.Limit.Families), FromModel: old.Model(), From: l.Route, To: to.Route, At: now.UTC(), ResetsAt: l.Limit.ResetsAt, Effort: effort}
	l.Moves = append(slices.Clone(l.Moves), m)
	l.Route, l.MoveSettings, l.State = to.Route, settings, Unknown
	l.PendingMove = nil
	l.Limit, l.SettledAt, l.ErrorClass, l.Outcome = nil, nil, "", ""
	return MovePlan{Lane: l, Agent: next, fromUsage: fromUsage}, true
}

func compatibleSettings(old, next config.Agent) bool {
	if RouteProvider(old) != RouteProvider(next) || next.Provider != "" && next.Provider != RouteProvider(next) {
		return false
	}
	if old.Adapter == "codex" {
		old, ok := old.WithEffort(next.Effort())
		if !ok {
			return false
		}
		a, b := *old.Codex, *next.Codex
		a.Model = b.Model
		return reflect.DeepEqual(a, b) && slices.Equal(a.ExtraArgs, config.CodexEffortArgs(next.Effort()))
	}
	a, b := *old.Claude, *next.Claude
	a.Model, a.Effort = b.Model, b.Effort
	if a.PermissionMode != b.PermissionMode {
		modes := []string{"plan", "acceptEdits", "auto", "bypassPermissions"}
		if slices.Index(modes, b.PermissionMode) < 0 || slices.Index(modes, b.PermissionMode) > slices.Index(modes, a.PermissionMode) {
			return false
		}
		a.PermissionMode = b.PermissionMode
	}
	for _, arg := range b.ExtraArgs {
		name, _, _ := strings.Cut(arg, "=")
		switch name {
		case "--effort", "--model", "--permission-mode", "--resume", "-r", "--continue", "-c", "--fork-session", "--session-id", "--dangerously-skip-permissions":
			return false
		}
	}
	if !slices.Equal(a.ExtraArgs, b.ExtraArgs) && slices.Equal(withoutClaudeAddDirs(a.ExtraArgs), b.ExtraArgs) {
		a.ExtraArgs = b.ExtraArgs
	}
	return reflect.DeepEqual(a, b)
}
