package supervise

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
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
	ProviderUsage(ctx context.Context, provider string) ([]decide.UsageWindow, error)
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
	switch decide.ReadLimitAnswer(obs, decide.LimitAnswer{SameTarget: a.Target == target, SameTurn: a.Turn == errorTurnKey(obs.ErrorTurn), At: a.At, ResetsAt: a.ResetsAt, LastSendAt: t.st.LastSendAttemptAt}, t.now) {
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
		obs.ResetsAt = a.ResetsAt
	}
	return obs
}

func (t *tick) usageAfterError(a adapter.Adapter, agent config.Agent) *state.UsageAfterError {
	dir := t.loop.StateDir
	last, err := state.LoadUsageAfterError(dir)
	if err != nil {
		t.warn("the last usage reading after an error could not be read, so none is taken: %v", err)
		return &state.UsageAfterError{Target: t.res.Target, At: t.now.UTC(), NotRead: "record_unreadable"}
	}
	if last != nil && last.Target == t.res.Target && !last.At.After(t.now) && t.now.Sub(last.At) < decide.UsageAfterErrorSpacing {
		return last
	}
	rec := state.UsageAfterError{Target: t.res.Target, At: t.now.UTC()}
	windows, model, err := t.routeUsage(a, agent)
	if err != nil {
		rec.NotRead = usageNotRead(err)
	} else if w, ok := decide.HighestUsage(windows, model, t.now); !ok {
		rec.NotRead = "no_windows"
	} else {
		rec.Window, rec.UsedPercent, rec.ResetsAt = w.Name, w.UsedPercent, w.ResetsAt.UTC()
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

func (t *tick) routeUsage(a adapter.Adapter, agent config.Agent) ([]decide.UsageWindow, string, error) {
	model := t.decisionInput.Obs.TurnModel
	if model == "" {
		model = agent.Model()
	}
	switch {
	case agent.BillingBasis().API():
		return nil, model, errors.New("metered_route")
	case t.opts.UsageReadsOff == nil || t.opts.RouteUsage == nil:
		return nil, model, errors.New("no_usage_reader")
	case t.opts.UsageReadsOff(agent.Account):
		return nil, model, errors.New("usage_reads_off")
	case t.left() < usageAfterErrorTime+5*time.Second:
		return nil, model, errors.New("no_time_left")
	}
	ctx, cancel := context.WithTimeout(t.ctx, usageAfterErrorTime)
	defer cancel()
	if r, ok := a.(providerUsageReader); ok && agent.Account == "" {
		windows, err := r.ProviderUsage(ctx, routeProvider(agent))
		return windows, model, err
	}
	windows, err := t.opts.RouteUsage(ctx, agent, model)
	return windows, model, err
}

func (t *tick) unknownErrorEvidence(u *state.UsageAfterError) []control.Evidence {
	obs := t.decisionInput.Obs
	ts := func(at time.Time) string { return at.UTC().Format(time.RFC3339) }
	out := []control.Evidence{{Key: "route", Type: "route", Value: t.res.Target}, {Key: "error_class", Type: "class", Value: string(decide.ErrUnknown)}, {Key: "last_at", Type: "time", Value: ts(t.now)}}
	add := func(key, kind, value string) {
		if value != "" && value != "unavailable" {
			out = append(out, control.Evidence{Key: key, Type: kind, Value: value})
		}
	}
	category, code := obs.Unfamiliar.Category, obs.Unfamiliar.Code
	if category == "" {
		category = obs.Evidence.Category
	}
	if code == "" {
		code = obs.Evidence.Code
	}
	add("error_category", "code", category)
	add("error_code", "code", code)
	if obs.Evidence.HTTPStatus != nil {
		add("http_status", "count", strconv.Itoa(*obs.Evidence.HTTPStatus))
	}
	if obs.Evidence.ExitCode != nil {
		add("exit_code", "count", strconv.Itoa(*obs.Evidence.ExitCode))
	}
	add("error_turn", "id", errorTurnKey(obs.ErrorTurn))
	if u.NotRead != "" {
		add("usage_not_read", "code", u.NotRead)
		return out
	}
	add("usage_window", "text", u.Window)
	add("usage_percent", "percent", strconv.FormatFloat(u.UsedPercent, 'f', -1, 64))
	add("usage_resets_at", "time", ts(u.ResetsAt))
	add("usage_read_at", "time", ts(u.At))
	if decide.LooksLikeALimit(u.UsedPercent, u.ResetsAt, t.now) {
		add("looks_like_a_limit", "flag", "true")
	}
	return out
}

func (t *tick) limitAnswerHelps(u *state.UsageAfterError) bool {
	if u.NotRead == "" && decide.LooksLikeALimit(u.UsedPercent, u.ResetsAt, t.now) {
		return true
	}
	if t.fb == nil || !contains(t.loop.Errors.FailoverOn, string(decide.ErrRateLimit)) {
		return false
	}
	return slices.ContainsFunc(t.fb.Candidates, func(c config.Candidate) bool { return c.ID != t.res.Target && !isNewThread(c) })
}

func (t *tick) unknownErrorText(u *state.UsageAfterError) string {
	usage := "Its usage could not be read, so nothing here says whether this is a limit."
	if u.NotRead == "" {
		usage = fmt.Sprintf("Its usage reads %s%% used in the %s window, which resets at %s.", strconv.FormatFloat(u.UsedPercent, 'f', -1, 64), u.Window, u.ResetsAt.UTC().Format(time.RFC3339))
		if decide.LooksLikeALimit(u.UsedPercent, u.ResetsAt, t.now) {
			usage += " It looks like a limit."
		}
	}
	return fmt.Sprintf("%s: needs a person: %s, on %s, and Looptender does not know what the error means. %s Nothing is sent or moved until you answer: looptender status shows what the error said and the answers.", t.loop.Name, t.res.Reason, t.res.Target, usage)
}
