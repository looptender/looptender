package nativelane

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

var familyName = regexp.MustCompile(`^[a-z0-9]{1,30}$`)

func turnLimit(st runner.Status, adapter, session string, models ...string) *Limit {
	if !sessionIDPattern.MatchString(session) {
		return nil
	}
	keys, ok := runner.LimitedTurnWindows(st, adapter, session)
	if !ok {
		return nil
	}
	l := &Limit{Turn: st.Record.StartedAt.UTC(), AllModels: adapter == "claude" && len(keys) == 0}
	if len(models) > 0 {
		l.Model = models[0]
	}
	for _, key := range keys {
		l.block(key)
	}
	return l
}

func familyOf(w decide.LimitWindow, model string) string {
	if name := w.Model(); name != "" {
		return name
	}
	key, ok := strings.CutPrefix(w.Key, "seven_day_")
	if ok && familyName.MatchString(key) && strings.Contains(strings.ToLower(model), key) {
		return key
	}
	return ""
}

func (l *Limit) block(key string) {
	w := decide.LimitWindow{Key: key}
	l.AllModels = l.AllModels || w.AllModels()
	if family := familyOf(w, l.Model); family != "" && !slices.Contains(l.Families, family) {
		l.Families = append(l.Families, family)
		slices.Sort(l.Families)
	}
}

func validFamilies(names []string, model string) bool {
	for i, name := range names {
		if name == "" || i > 0 && names[i-1] >= name {
			return false
		}
		if accounts.ClaudeWindowModel(name) == "" && familyOf(decide.LimitWindow{Key: "seven_day_" + name}, model) != name {
			return false
		}
	}
	return true
}

func WindowLimit(w decide.LimitWindow, models ...string) Limit {
	l := Limit{AllModels: w.AllModels()}
	if len(models) > 0 {
		l.Model = models[0]
	}
	if family := familyOf(w, l.Model); family != "" {
		l.Families = []string{family}
	}
	return l
}

func (l Limit) Covers(model string) bool {
	return l.AllModels || slices.ContainsFunc(l.Families, func(name string) bool {
		if family := accounts.ClaudeWindowModel(name); family != "" {
			return accounts.ClaudeModelMatches(family, model)
		}
		return strings.Contains(strings.ToLower(model), name)
	})
}

func (l Lane) freshTurn(at time.Time) bool {
	return !at.IsZero() && !at.Before(l.lastStart()) && (len(l.Moves) == 0 || at.After(l.Moves[len(l.Moves)-1].Turn))
}

func MoveScope(w decide.LimitWindow, keys []string, blocked bool, model string) Limit {
	scope := WindowLimit(w, model)
	if blocked || scope.AllModels {
		return Limit{Model: model, AllModels: true}
	}
	for _, key := range keys {
		scope.block(key)
	}
	return scope
}

func UsageLimitFor(u state.UsageLimit, provider, login string) (Limit, bool) {
	if u.Provider != "" && provider != "" && u.Provider != provider || u.MoveLogin != "" && login != "" && u.MoveLogin != login {
		return Limit{}, false
	}
	scope := MoveScope(u.Window, u.MoveWindows, u.MoveLoginBlocked, u.MoveModel)
	if provider == "claude-code" && len(u.MoveWindows) == 0 && u.Window.Key == "" && u.Window.Reason == "" || scope.Model == "" && len(scope.Families) == 0 {
		scope.AllModels = true
	}
	return scope, true
}

func (f File) WithRecentLimits(dir string, resolve Resolver, now time.Time) File {
	f.Lanes = slices.Clone(f.Lanes)
	for i, l := range f.Lanes {
		if l.Limit != nil || l.State != Running && (l.State != Errored || l.ErrorClass != string(decide.ErrRateLimit)) {
			continue
		}
		l.MoveLogin = l.loginForLimits(dir)
		a, ok := resolve(l.Route)
		var model string
		if ok && a.Adapter == l.Adapter && l.MoveLogin != "" && MoveLogin(a) == l.MoveLogin {
			model = a.Model()
		}
		turn := runner.Dir(l.currentTurn(dir))
		st, err := turn.Status()
		if err != nil || st.Phase != runner.Finished || !l.freshTurn(st.Record.StartedAt) {
			continue
		}
		id, err := turn.InspectSession()
		if err != nil || l.SessionID != "" && id != l.SessionID {
			continue
		}
		if id == "" {
			if spec, ok := runner.SpecFor(l.Adapter); ok {
				id = spec.Read(st).Session
			}
		}
		limit := turnLimit(st, l.Adapter, id, model)
		if limit == nil {
			continue
		}
		if spec, ok := runner.SpecFor(l.Adapter); ok {
			limit.ResetsAt = spec.Read(st).ResetsAt
		}
		f.Lanes[i].MoveLogin = l.MoveLogin
		f.Lanes[i].Limit = limit
		if l.SettledAt == nil {
			f.Lanes[i].SettledAt = &now
		}
		if l.State == Running || model == "" || l.Adapter == "codex" {
			limit.AllModels = true
		}
	}
	return f
}
