package main

import (
	"slices"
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

const unknownErrorReason = "Looptender does not recognise this error."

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
	out.Route, out.UsageWindow, out.Category, out.Code = "", "", "", ""
	return &out
}

func (e *studioUnknownError) withoutAsLimit() *studioUnknownError {
	if e == nil {
		return nil
	}
	out := *e
	out.Answers = slices.DeleteFunc(slices.Clone(e.Answers), func(a string) bool { return a == control.AnswerAsLimit })
	return &out
}

func withoutAsLimit(s studioSnapshot) studioSnapshot {
	for i := range s.Loops {
		s.Loops[i].UnknownError = s.Loops[i].UnknownError.withoutAsLimit()
	}
	return s
}

func asLimitRefusal(f control.File, question, origin string, now time.Time) string {
	switch {
	case question == "":
		return ""
	case origin != panelChangeOrigin:
		return "supervised_session"
	}
	return asLimitIssue(f, question, now)
}

func asLimitRefused(code string) panelResult {
	text := "The question you answered is closed or another one is open now. Nothing was changed. Read the loop again."
	switch code {
	case issueWindowReset:
		text = "That window has reset. Try again instead. Nothing was changed."
	case issueNotOffered:
		text = "This question cannot be answered as a limit: nothing the loop is configured with would help. Nothing was changed."
	}
	return panelResult{Outcome: "refused", Code: code, Text: text, Retry: code == issueQuestionChanged}
}

func asLimitReview(r *panelReviewed, question string, now time.Time) *panelResult {
	ctl, why := panelReadControl(r.entry.StateDir)
	if why != "" {
		return &panelResult{Outcome: "refused", Text: why, Retry: true}
	}
	if code := asLimitIssue(ctl, question, now); code != "" {
		refused := asLimitRefused(code)
		return &refused
	}
	cfg, loaded := clientConfig(r.entry)
	reviewed := ctl
	if loaded {
		reviewed = withSavedHold(r.entry.ConfigPath, cfg, ctl)
	}
	if controlDigest(reviewed) != r.digest {
		return &panelResult{Outcome: "review_again", Text: "The loop changed while this review was prepared. Nothing was changed. Review it again.", Retry: true}
	}
	effect := txt(asLimitAnyEffect)
	if loaded {
		effect = asLimitEffect(cfg, atLimitFactsRead(r.entry, cfg, now), ctl.Question, now)
	}
	if !ctl.Enabled {
		effect = txt(asLimitOffEffect, effect)
	}
	if ends := endedByAnswer(ctl); ends != "" {
		effect = txt("This also ends "+ends+". ", effect)
	}
	replaced := func(line dockText) bool {
		return slices.Contains([]string{resumeAnswerLine, resumeNewEpisodeLine, resumeSendsNothingLine, resumeTicketLine}, line.render(now))
	}
	once := "It counts as a usage limit once, for this error only."
	if slices.ContainsFunc(r.preview.Lines, func(line dockText) bool { return line.render(now) == resumeNewEpisodeLine }) {
		once += " The counts of re-prompts and nudges start over."
	}
	for _, p := range []*panelPreview{&r.preview, &r.studio} {
		p.Title, p.Confirm = "Treat the error of "+r.loop+" as a limit?", "Treat it as a limit"
		rest := slices.DeleteFunc(slices.Clone(p.Lines), replaced)
		p.Lines = append([]dockText{effect, txt(once), txt("It creates no new BB thread.")}, rest...)
	}
	return nil
}

const asLimitAnyEffect = "The next check does the first of these that is possible: it steps down to a weaker model on the same account, moves to another configured route, or waits for the limit to reset. If none is possible, it tries again on the same route."

const asLimitOffEffect = "Supervision is off for this loop, so nothing happens until it is enabled. After that: "

func asLimitEffect(cfg *config.Config, at *atLimitFacts, q *control.Question, now time.Time) dockText {
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil || st.Target() != q.Said("route") {
		return txt(asLimitAnyEffect)
	}
	setting, err := state.LoadModelStepSetting(cfg.Loop.StateDir)
	if err != nil {
		return txt(asLimitAnyEffect)
	}
	var reset time.Time
	if q.Said("looks_like_a_limit") == "true" {
		reset, _ = time.Parse(time.RFC3339, q.Said("usage_resets_at"))
	}
	allModels := q.Said("usage_all_models") == "true" && reset.After(now)
	if to := q.Said("step_to"); to != "" && !allModels {
		if setting == nil {
			return txt(asLimitAnyEffect)
		}
		if i := slices.Index(setting.Models, q.Said("step_from")); i < 0 || i+1 >= len(setting.Models) || setting.Models[i+1] != to {
			return txt(asLimitAnyEffect)
		}
		return txt("The next check steps down from " + q.Said("step_from") + " to " + to + ", on the same account.")
	}
	if at == nil {
		return txt(asLimitAnyEffect)
	}
	var waits dockText
	if reset.After(now) {
		waits = txt("The loop waits for the limit to reset at ", tm(reset, "datetime"), ".")
		if reset.Sub(now) <= at.facts.WaitIfResetWithin {
			return waits
		}
	}
	f := at.facts
	f.Control = decide.Control{Enabled: true}
	f.Routes = slices.DeleteFunc(slices.Clone(f.Routes), func(r decide.LimitRoute) bool { return r.NewThread })
	f.Healthy = slices.DeleteFunc(slices.Clone(f.Healthy), func(id string) bool {
		return !slices.ContainsFunc(f.Routes, func(r decide.LimitRoute) bool { return r.ID == id })
	})
	f.Reading = false
	next := decide.NextAtLimit(f)
	switch {
	case next.Kind == decide.AtLimitNext:
		return txt("The next check moves the loop to " + asLimitRouteName(cfg, next.Route.ID) + ", if that route passes its check.")
	case next.Kind == decide.AtLimitWaits && len(f.Routes) == 0 && len(waits) > 0, next.Kind == decide.AtLimitWaits && next.Why == decide.AtLimitWhyHandoffOff && len(waits) > 0:
		return waits
	}
	return txt(asLimitAnyEffect)
}

func asLimitRouteName(cfg *config.Config, id string) string {
	chain := &dockChainInput{Primary: cfg.Loop.PrimaryCandidate()}
	if fb := currentRoutes(cfg); fb != nil {
		chain.Candidates = fb.Candidates
	}
	name := dockRouteNamesOf(chain).of(incident.TargetKey(id))
	for _, c := range append([]config.Candidate{chain.Primary}, chain.Candidates...) {
		if c.ID == id && c.BillingBasis().API() {
			name += " (billed per use)"
		}
	}
	return name
}
