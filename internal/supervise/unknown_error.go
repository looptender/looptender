package supervise

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

const usageAfterErrorTime = 15 * time.Second

const limitAnswerNoConversation = "limit_answer_starts_no_conversation"

type RouteUsageFunc func(ctx context.Context, agent config.Agent, model string) ([]decide.UsageWindow, error)

type providerUsageReader interface {
	ProviderUsage(ctx context.Context, provider, model string) ([]decide.UsageWindow, error)
}

var usageReason = regexp.MustCompile(`^[a-z_]{1,40}$`)

func (t *tick) answeredLimit(target string, obs decide.Observation) decide.Observation {
	a, err := state.LoadLimitAnswer(t.loop.StateDir)
	if err != nil {
		t.warn("the answer to treat an error as a limit could not be read, so it is not used: %v", err)
		return obs
	}
	if a == nil {
		return obs
	}
	said := errorSaid(obs)
	if said.Code == adapter.CodeNotRead && a.Error.Code != adapter.CodeNotRead && a.Turn != "" {
		said.Category, said.Code = a.Error.Category, a.Error.Code
	}
	agent, configured := t.routeAgent(target)
	sameModel := a.Model == turnModel(obs, agent) || agent.Adapter == "bb" && obs.TurnModel == "" && a.Turn != ""
	switch decide.ReadLimitAnswer(obs, decide.LimitAnswer{SameTarget: configured && a.Target == target && a.Account == accountKey(agent), SameTurn: sameModel && a.Turn == errorTurnKey(obs.ErrorTurn), SameError: a.Error == said, At: a.At, ResetsAt: a.ResetsAt, LastSendAt: t.st.LastSendAttemptAt}, t.now) {
	case decide.LimitAnswerWaits:
		return obs
	case decide.LimitAnswerOver:
		if !t.opts.DryRun {
			if err := state.DropLimitAnswer(t.loop.StateDir); err != nil {
				t.warn("a used answer could not be removed: %v", err)
			}
		}
		return obs
	}
	t.limitAnswered, t.res.LimitAnswered = true, true
	obs.ErrorClass = decide.ErrRateLimit
	if a.ResetsAt.After(t.now) {
		obs.ResetsAt, obs.LimitModel, obs.LimitWindow = a.ResetsAt, obs.TurnModel, decide.CleanLimitWindow(a.Window, a.Window, "")
		t.answerForAllModels = a.AllModels
	} else {
		obs.NoResetLimit = true
	}
	return obs
}

func turnModel(obs decide.Observation, agent config.Agent) string {
	return cmp.Or(obs.TurnModel, agent.Model())
}

func accountKey(agent config.Agent) string {
	var home string
	switch {
	case agent.Claude != nil:
		home = agent.Claude.Env["CLAUDE_CONFIG_DIR"]
	case agent.Codex != nil:
		home = agent.Codex.Env["CODEX_HOME"]
	}
	return errorTurnKey(strings.Join([]string{agent.Adapter, agent.Provider, agent.Account, agent.Group, agent.Billing, home}, "\x00"))
}

func errorSaid(obs decide.Observation) state.ErrorSaid {
	shown := func(v string) string {
		if v == "unavailable" {
			return ""
		}
		return v
	}
	number := func(n *int) string {
		if n == nil {
			return ""
		}
		return strconv.Itoa(*n)
	}
	return state.ErrorSaid{Category: cmp.Or(obs.Unfamiliar.Category, shown(obs.Evidence.Category)), Code: cmp.Or(obs.Unfamiliar.Code, shown(obs.Evidence.Code)),
		HTTPStatus: number(obs.Evidence.HTTPStatus), ExitCode: number(obs.Evidence.ExitCode)}
}

func (t *tick) endUnfamiliarTry() {
	if t.opts.DryRun {
		return
	}
	if err := state.DropUnfamiliarTry(t.loop.StateDir); err != nil {
		t.warn("the record of re-prompts after unfamiliar errors could not be removed: %v", err)
	}
}

func (t *tick) unfamiliarTry(target string, obs decide.Observation) (tried bool, since time.Duration) {
	dir := t.loop.StateDir
	last, err := state.LoadUnfamiliarTry(dir)
	if err != nil {
		t.warn("the record of re-prompts after unfamiliar errors could not be read, so every re-prompt of this episode counts: %v", err)
		return t.st.Reprompts > 0, t.loop.Errors.Backoff.Duration
	}
	if t.limitAnswered || obs.State != decide.Error {
		return false, 0
	}
	if t.res.NewEpisode != "" {
		last = nil
	}
	name := ""
	if decide.HasItsOwnReprompt(obs) {
		if obs.Unfamiliar.Code == adapter.CodeNotRead && last != nil && last.Target == target && last.Error != "" {
			name = last.Error
		} else {
			name = errorTurnKey(obs.Unfamiliar.Category + "\x00" + obs.Unfamiliar.Code)
		}
	}
	if name == "" && last == nil {
		return false, 0
	}
	next := decide.NextUnfamiliarTry(last, target, name, t.st.Reprompts, t.now.UTC())
	if !t.opts.DryRun && (last == nil || !reflect.DeepEqual(*last, next)) {
		if err := state.SaveUnfamiliarTry(dir, next); err != nil {
			t.warn("the record of re-prompts after unfamiliar errors could not be saved, so every re-prompt of this episode counts: %v", err)
			return t.st.Reprompts > 0, t.loop.Errors.Backoff.Duration
		}
	}
	return name != "" && next.Spent(t.loop.Errors.MaxReprompts), t.now.Sub(next.Since)
}

func (t *tick) usageAfterError(a adapter.Adapter, agent config.Agent) *state.UsageAfterError {
	dir := t.loop.StateDir
	last, err := state.LoadUsageAfterError(dir)
	if err != nil {
		t.warn("the last usage reading after an error could not be read, so none is taken: %v", err)
		return &state.UsageAfterError{Target: t.res.Target, At: t.now.UTC(), NotRead: "record_unreadable"}
	}
	model := turnModel(t.decisionInput.Obs, agent)
	if last != nil && last.Target == t.res.Target && last.Model == model && !last.At.After(t.now) && t.now.Sub(last.At) < decide.UsageAfterErrorSpacing {
		return last
	}
	rec := state.UsageAfterError{Target: t.res.Target, Model: model, At: t.now.UTC()}
	windows, err := t.routeUsage(a, agent, model)
	if err != nil {
		rec.NotRead = usageNotRead(err)
	} else if w, ok := decide.HighestUsage(windows, t.now); !ok {
		rec.NotRead = "no_windows"
	} else {
		rec.Window, rec.AllModels, rec.UsedPercent, rec.ResetsAt = w.Name, w.AllModels, w.UsedPercent, w.ResetsAt.UTC()
	}
	if err := state.SaveUsageAfterError(dir, rec); err != nil {
		t.warn("the usage reading after an error could not be recorded: %v", err)
	}
	return &rec
}

func usageNotRead(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case usageReason.MatchString(err.Error()):
		return err.Error()
	}
	return "usage_unavailable"
}

func (t *tick) routeUsage(a adapter.Adapter, agent config.Agent, model string) ([]decide.UsageWindow, error) {
	switch {
	case agent.BillingBasis().API():
		return nil, errors.New("metered_route")
	case t.opts.UsageReadsOff == nil || t.opts.RouteUsage == nil:
		return nil, errors.New("no_usage_reader")
	case t.opts.UsageReadsOff(agent.Account):
		return nil, errors.New("usage_reads_off")
	case t.left() < usageAfterErrorTime+5*time.Second:
		return nil, errors.New("no_time_left")
	}
	ctx, cancel := context.WithTimeout(t.ctx, usageAfterErrorTime)
	defer cancel()
	if r, ok := a.(providerUsageReader); ok && agent.Account == "" {
		return r.ProviderUsage(ctx, routeProvider(agent), model)
	}
	return t.opts.RouteUsage(ctx, agent, model)
}

func (t *tick) unknownErrorEvidence(u *state.UsageAfterError) []control.Evidence {
	obs := t.decisionInput.Obs
	ts := func(at time.Time) string { return at.UTC().Format(time.RFC3339) }
	out := []control.Evidence{{Key: "route", Type: "route", Value: t.res.Target}, {Key: "error_class", Type: "class", Value: string(decide.ErrUnknown)}, {Key: "last_at", Type: "time", Value: ts(t.now)}}
	add := func(key, kind, value string) {
		if value != "" {
			out = append(out, control.Evidence{Key: key, Type: kind, Value: value})
		}
	}
	said := errorSaid(obs)
	add("error_category", "code", said.Category)
	add("error_code", "code", said.Code)
	add("http_status", "count", said.HTTPStatus)
	add("exit_code", "count", said.ExitCode)
	add("error_turn", "id", errorTurnKey(obs.ErrorTurn))
	if agent, ok := t.routeAgent(t.res.Target); ok {
		add("model", "text", turnModel(obs, agent))
		add("account_key", "id", accountKey(agent))
	}
	if u.NotRead != "" {
		add("usage_not_read", "code", u.NotRead)
		return out
	}
	add("usage_window", "text", u.Window)
	if u.AllModels {
		add("usage_all_models", "flag", "true")
	}
	add("usage_percent", "percent", strconv.FormatFloat(u.UsedPercent, 'f', -1, 64))
	add("usage_resets_at", "time", ts(u.ResetsAt))
	add("usage_read_at", "time", ts(u.At))
	if decide.LooksLikeALimit(u.UsedPercent, u.ResetsAt, t.now) {
		add("looks_like_a_limit", "flag", "true")
	}
	return out
}

func (t *tick) limitAnswerHelps(a adapter.Adapter, u *state.UsageAfterError) bool {
	if u.NotRead == "" && decide.LooksLikeALimit(u.UsedPercent, u.ResetsAt, t.now) || t.canStepDown(a) {
		return true
	}
	if t.fb == nil || !contains(t.loop.Errors.FailoverOn, string(decide.ErrRateLimit)) {
		return false
	}
	agent, _ := t.routeAgent(t.res.Target)
	return slices.ContainsFunc(t.fb.Candidates, func(c config.Candidate) bool {
		return c.ID != t.res.Target && !c.Disabled && !isNewThread(c) && (agent.Group == "" || c.Group != agent.Group)
	})
}

func (t *tick) canStepDown(a adapter.Adapter) bool {
	_, to := t.stepDownModels(a)
	return to != ""
}

func (t *tick) stepDownModels(a adapter.Adapter) (from, to string) {
	obs := t.decisionInput.Obs
	model := state.ModelFamily(obs.TurnModel)
	if _, ok := a.(adapter.ModelSetter); !ok || t.res.Target != state.Primary || model == "" || obs.ErrorTurn == "" {
		return "", ""
	}
	setting, err := state.LoadModelStepSetting(t.loop.StateDir)
	if err != nil || setting == nil {
		return "", ""
	}
	rec, err := state.LoadModelStep(t.loop.StateDir)
	if err != nil {
		return "", ""
	}
	from, to, _ = nextModel(setting, rec, model)
	return from, to
}

func (t *tick) stepDownEvidence(a adapter.Adapter) []control.Evidence {
	from, to := t.stepDownModels(a)
	if to == "" {
		return nil
	}
	return []control.Evidence{{Key: "step_from", Type: "text", Value: from}, {Key: "step_to", Type: "text", Value: to}}
}

func (t *tick) unknownErrorText(u *state.UsageAfterError) string {
	usage := "Its usage could not be read, so nothing here says whether this is a limit."
	if u.NotRead == "" {
		usage = fmt.Sprintf("Its usage reads %s%% used in the %s window, which resets at %s.", strconv.FormatFloat(u.UsedPercent, 'f', -1, 64), u.Window, u.ResetsAt.UTC().Format(time.RFC3339))
		if decide.LooksLikeALimit(u.UsedPercent, u.ResetsAt, t.now) {
			usage += " It looks like a limit."
		}
	}
	return fmt.Sprintf("%s: needs a person: %s, on %s. Looptender does not recognise this error. %s Nothing is sent or moved until you answer: looptender status shows what the error said and the answers.", t.loop.Name, t.res.Reason, t.res.Target, usage)
}
