package main

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
)

type limitsView struct {
	id, provider, model, effort, account string

	kind, permission, lanesPermission, lanesModel string

	reach *limitsReach

	switchAt float64
	off      bool
	step     int
	kept     bool

	movesLanes   bool
	providerRule bool
}

var limitsKindSaid = map[string][2]string{
	limitsKindSame:     {"carries on in the same conversation", "carried on in the same conversation"},
	limitsKindNew:      {"starts a new conversation", "started a new conversation"},
	limitsKindHeadless: {"works in a session of its own", "worked in a session of its own"},
}

var limitsKindStarts = map[string]string{
	limitsKindSame:     "in the same conversation",
	limitsKindNew:      "in a new conversation",
	limitsKindHeadless: "in a session of its own",
}

func limitsPermissionText(a config.Agent) string {
	if a.Antigravity != nil {
		_, text := limitsPermission(a, config.Agent{}, false)
		return text
	}
	if said := limitsPermissionSaid[limitsPermissionWord(a)]; said != "" {
		return said
	}
	mode := limitsHeadlessPermissionOf(a)
	if a.Claude != nil {
		mode = claudePermissionMode(*a.Claude)
	}
	if mode == "" {
		return "not set"
	}
	return "its own setting, " + mode
}

func limitsSharesOf(at float64) string {
	return strconv.FormatFloat(math.Round(at*1000)/10, 'f', -1, 64) + "%"
}

func limitsMovesEarly(at float64) bool { return at > 0 && at < 1 }

func limitsWrittenEffort(a config.Agent) string {
	effort := ""
	if a.Codex != nil {
		for _, arg := range limitsReadArgs(a.Codex.ExtraArgs, false) {
			if key, value := arg.setting(); key == "model_reasoning_effort" {
				effort = strings.Trim(value, `"' `)
			}
		}
	}
	return effort
}

func limitsViewOf(l config.Loop, x config.Candidate, step int) limitsView {
	v := limitsView{id: x.ID, provider: x.Provider, model: x.Model(), effort: firstNonEmptyText(x.Agent.Effort(), limitsWrittenEffort(x.Agent)), account: x.Account, kind: limitsKind(x.Agent, l.Agent), switchAt: x.SwitchAt, off: x.Disabled, step: step}
	if v.kind != limitsKindSame {
		v.permission = limitsPermissionText(x.Agent)
	}
	if v.kind == limitsKindHeadless {
		reach := limitsReachOf(x.Agent)
		v.reach = &reach
	}
	v.providerRule = x.Lanes == config.LanesNewProvider
	v.movesLanes = x.BB.MovesLanes() || x.Lanes == config.LanesSame
	if x.BB != nil && x.BB.NewThread {
		v.lanes(x.BB)
	}
	return v
}

func (v *limitsView) lanes(b *config.BB) {
	switch {
	case !b.ReplacesChildren():
		v.lanesModel = "their own model"
	case b.ChildModel == "":
		v.lanesModel, v.lanesPermission = "the step's own model", limitsPermissionSaid[b.SuccessorPermission()]
	default:
		v.lanesModel, v.lanesPermission = limitsShortWords(v.provider, b.ChildModel, b.ChildReasoning), limitsPermissionSaid[b.SuccessorPermission()]
	}
}

func limitsRouteView(rt config.Route, step int) limitsView {
	v := limitsView{id: rt.ID, provider: rt.Provider, model: rt.Model, effort: rt.Effort, account: rt.Account, kind: rt.Enter, switchAt: rt.SwitchAt, off: rt.Disabled, step: step, movesLanes: rt.Lanes == config.LanesSame}
	if rt.Enter == config.EnterNewConversation {
		b := &config.BB{NewThread: true, Model: rt.Model, Reasoning: rt.Effort, PermissionMode: rt.PermissionMode, ChildModel: rt.ChildModel, ChildReasoning: rt.ChildReasoning}
		v.permission = limitsPermissionSaid[b.NewThreadPermission()]
		v.lanes(b)
	}
	return v
}

func (s *limitsSetup) accountSaid(id string) string {
	if id == "" {
		return "its usual account"
	}
	if s.catalog != nil {
		if at := slices.IndexFunc(s.catalog.Entries, func(e accounts.Entry) bool { return e.ID == id }); at >= 0 {
			return setupLabel(s.catalog.Entries[at])
		}
	}
	return "an account that is not in the accounts list"
}

func (s *limitsSetup) lines(before, after []limitsView) (string, string) {
	used := map[string]map[string]bool{}
	for _, v := range slices.Concat(before, after) {
		if used[v.provider] == nil {
			used[v.provider] = map[string]bool{}
		}
		used[v.provider][v.account] = true
	}
	line := func(list []limitsView) string {
		parts := []string{}
		for _, v := range list {
			words := limitsShortWords(v.provider, v.model, v.effort)
			if len(used[v.provider]) > 1 {
				words += " on " + s.accountSaid(v.account)
			}
			if slices.ContainsFunc(list, func(o limitsView) bool {
				return o.kind != v.kind && o.provider == v.provider && strings.EqualFold(o.model, v.model) && o.effort == v.effort && o.account == v.account
			}) {
				words += " " + limitsKindStarts[v.kind]
			}
			if v.providerRule {
				words += " (new provider for lanes)"
			}
			if v.off {
				words += " (off)"
			}
			if !slices.Contains(parts, words) {
				parts = append(parts, words)
			}
		}
		if len(parts) == 0 {
			return limitsNoList
		}
		return strings.Join(parts, ", then ")
	}
	return line(before), line(after)
}

func limitsPair(before, after []limitsView, i int) *limitsView {
	if at := slices.IndexFunc(before, func(b limitsView) bool { return b.id == after[i].id }); at >= 0 {
		return &before[at]
	}
	free := []int{}
	for at, b := range before {
		if b.provider == after[i].provider && strings.EqualFold(b.model, after[i].model) && !slices.ContainsFunc(after, func(a limitsView) bool { return a.id == b.id }) {
			free = append(free, at)
		}
	}
	for _, a := range after[:i] {
		if len(free) > 0 && a.provider == after[i].provider && strings.EqualFold(a.model, after[i].model) && !slices.ContainsFunc(before, func(b limitsView) bool { return b.id == a.id }) {
			free = free[1:]
		}
	}
	if len(free) == 0 {
		return nil
	}
	return &before[free[0]]
}

func (s *limitsSetup) differences(before, after []limitsView, wants func(int) limitsSetupStep) []string {
	out := []string{}
	for i, now := range after {
		say := func(format string, a ...any) {
			if text := fmt.Sprintf("Step %d ", now.step+1) + fmt.Sprintf(format, a...); !slices.Contains(out, text) {
				out = append(out, text)
			}
		}
		early := "moves on early, at " + limitsSharesOf(now.switchAt) + " used."
		old := limitsPair(before, after, i)
		if old == nil {
			if wants(now.step).Account != "" && now.account != "" {
				say("uses %s.", s.accountSaid(now.account))
			}
			if limitsMovesEarly(now.switchAt) {
				say("%s", early)
			}
			continue
		}
		want := wants(now.step)
		switch {
		case old.account != now.account:
			say("now uses %s. It used %s.", s.accountSaid(now.account), s.accountSaid(old.account))
		case !now.kept && want.Provider != "" && want.Account == "" && now.account != "":
			say("stays on %s.", s.accountSaid(now.account))
		}
		if old.kind != now.kind && limitsKindSaid[old.kind][1] != "" {
			say("now %s. Before, it %s.", limitsKindSaid[now.kind][0], limitsKindSaid[old.kind][1])
		}
		if old.permission != now.permission && old.permission != "" && now.permission != "" {
			if want.Permission == "" && want.Provider != "" {
				say("gets the permission it has now, %s. It was set to %s.", now.permission, old.permission)
			} else {
				say("gets another permission: %s. It was %s.", now.permission, old.permission)
			}
		}
		if was, is := old.reach, now.reach; was != nil && is != nil && !was.everywhere && !is.everywhere {
			switch {
			case is.network && !was.network:
				say("now has network access. It did not before.")
			case was.network && !is.network:
				say("no longer has network access.")
			}
			if folders := (limitsReach{folders: was.folders}); !folders.covers(limitsReach{folders: is.folders}) || !(limitsReach{folders: is.folders}).covers(folders) {
				say("now has %s. It had %s.", limitsFoldersSaid(is.folders), limitsFoldersSaid(was.folders))
			}
		}
		if old.lanesPermission != now.lanesPermission && old.lanesPermission != "" && now.lanesPermission != "" {
			say("gives lanes another permission: at most %s. It was %s.", now.lanesPermission, old.lanesPermission)
		}
		if old.lanesModel != now.lanesModel && old.lanesModel != "" && now.lanesModel != "" {
			say("puts lanes on %s. It was %s.", now.lanesModel, old.lanesModel)
		}
		if old.providerRule && !now.providerRule {
			say("no longer allows a new session for lanes from another provider.")
		}
		if old.movesLanes && !now.movesLanes {
			say("no longer moves lanes that stop at a limit.")
		}
		switch was, is := limitsMovesEarly(old.switchAt), limitsMovesEarly(now.switchAt); {
		case was && !is:
			say("no longer moves on early. It did at %s used.", limitsSharesOf(old.switchAt))
		case was && old.switchAt != now.switchAt:
			say("%s It was %s.", early, limitsSharesOf(old.switchAt))
		case is && !was:
			say("%s", early)
		}
		if old.effort != "" && now.effort == "" {
			say("has no effort set any more. It was %s.", old.effort)
		}
	}
	return out
}
