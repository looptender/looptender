package main

import (
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
)

type studioUnknownError struct {
	unknownErrorStatus
	Route       string `json:"route,omitempty"`
	UsageWindow string `json:"usageWindow,omitempty"`
	RouteText   string `json:"routeText"`
	UsageText   string `json:"usageText"`
}

func studioUnknownErrorOf(st *statusOut, names dockRouteNames) *studioUnknownError {
	if st == nil || st.UnknownError == nil || !st.Control.AwaitingUser {
		return nil
	}
	e := *st.UnknownError
	out := &studioUnknownError{unknownErrorStatus: e, Route: e.Route, UsageWindow: e.UsageWindow, RouteText: names.of(incident.TargetKey(e.Route))}
	e.UsageWindow = usageWindowWords(e.UsageWindow)
	out.UsageText = e.usage()
	return out
}

func usageWindowWords(window string) string {
	switch w := decide.CleanLimitWindow(window, window, ""); w.Kind() {
	case "five_hour":
		return "5-hour"
	case "weekly":
		return "weekly"
	case "weekly_model":
		return "weekly " + w.Model()
	}
	return "usage"
}

func (e *studioUnknownError) shown(identifiers bool) *studioUnknownError {
	if e == nil || identifiers {
		return e
	}
	out := *e
	out.Route, out.UsageWindow = "", ""
	return &out
}

func asLimitRefusal(f control.File, question, origin string) string {
	switch {
	case question == "":
		return ""
	case origin != panelChangeOrigin:
		return "supervised_session"
	}
	return asLimitIssue(f, question)
}

func asLimitRefused(code string) panelResult {
	text := "The question you answered is closed or another one is open now. Nothing was changed. Read the loop again."
	if code == issueNotOffered {
		text = "This question cannot be answered as a limit: nothing the loop is configured with would help. Nothing was changed."
	}
	return panelResult{Outcome: "refused", Code: code, Text: text, Retry: code == issueQuestionChanged}
}

func asLimitReview(r *panelReviewed, question string, now time.Time) *panelResult {
	ctl, why := panelReadControl(r.entry.StateDir)
	if why != "" {
		return &panelResult{Outcome: "refused", Text: why, Retry: true}
	}
	if code := asLimitIssue(ctl, question); code != "" {
		refused := asLimitRefused(code)
		return &refused
	}
	if controlDigest(ctl) != r.digest {
		return &panelResult{Outcome: "review_again", Text: "The loop changed while this review was prepared. Nothing was changed. Review it again.", Retry: true}
	}
	effect := asLimitAnyEffect
	if cfg, ok := clientConfig(r.entry); ok {
		effect = asLimitEffect(cfg, atLimitFactsRead(r.entry, cfg, now), ctl.Question, now)
	}
	for _, p := range []*panelPreview{&r.preview, &r.studio} {
		p.Title, p.Confirm = "Treat the error of "+r.loop+" as a limit?", "Treat it as a limit"
		p.Lines = append([]dockText{txt(effect), txt("It counts as a usage limit once, for this error only."), txt("It creates no new BB thread.")}, p.Lines...)
	}
	return nil
}

const asLimitAnyEffect = "The next check does one of three things: it steps down to a weaker model on the same account, moves to another configured route, or waits for the limit to reset."

func asLimitEffect(cfg *config.Config, at *atLimitFacts, q *control.Question, now time.Time) string {
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil || st.Target() != q.Said("route") {
		return asLimitAnyEffect
	}
	setting, err := state.LoadModelStepSetting(cfg.Loop.StateDir)
	if err != nil {
		return asLimitAnyEffect
	}
	if to := q.Said("step_to"); to != "" {
		if setting == nil {
			return asLimitAnyEffect
		}
		if i := slices.Index(setting.Models, q.Said("step_from")); i < 0 || i+1 >= len(setting.Models) || setting.Models[i+1] != to {
			return asLimitAnyEffect
		}
		return "The next check steps down from " + q.Said("step_from") + " to " + to + ", on the same account."
	}
	if at == nil {
		return asLimitAnyEffect
	}
	var reset time.Time
	if q.Said("looks_like_a_limit") == "true" {
		reset, _ = time.Parse(time.RFC3339, q.Said("usage_resets_at"))
	}
	waits := ""
	if reset.After(now) {
		waits = "The loop waits for the limit to reset at " + reset.UTC().Format(time.RFC3339) + "."
		if reset.Sub(now) <= at.facts.WaitIfResetWithin {
			return waits
		}
	}
	f := at.facts
	f.Control = decide.Control{Enabled: f.Control.Enabled}
	f.Routes = slices.DeleteFunc(slices.Clone(f.Routes), func(r decide.LimitRoute) bool { return r.NewThread })
	f.Healthy = slices.DeleteFunc(slices.Clone(f.Healthy), func(id string) bool {
		return !slices.ContainsFunc(f.Routes, func(r decide.LimitRoute) bool { return r.ID == id })
	})
	f.Reading = false
	next := decide.NextAtLimit(f)
	switch {
	case next.Kind == decide.AtLimitNext:
		return "The next check moves the loop to " + strings.Join(nonEmptyStrings(studioProviderName(next.Route.Provider), next.Route.Model), " · ") + ", if that route passes its check."
	case next.Kind == decide.AtLimitWaits && len(f.Routes) == 0 && waits != "", next.Kind == decide.AtLimitWaits && next.Why == decide.AtLimitWhyHandoffOff && waits != "":
		return waits
	}
	return asLimitAnyEffect
}
