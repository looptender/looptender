package main

import (
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/adapter/capability"
	"github.com/looptender/looptender/internal/ask"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

const (
	limitsAbilityYes       = "yes"
	limitsAbilitySometimes = "sometimes"
	limitsAbilityNo        = "no"

	limitsWatchedText = "Looptender can see this session but cannot move it."
)

var limitsPlaces = map[string]limitPlanPlace{
	"bb":                      {Code: "bb_thread", Text: "BB thread", said: "A BB thread"},
	"claude":                  {Code: "claude_headless", Text: "Claude Code, headless", said: "Headless Claude Code"},
	"codex":                   {Code: "codex_headless", Text: "Codex, headless", said: "Headless Codex"},
	"cursor":                  {Code: "grok_build", Text: "Grok Build", said: "Grok Build"},
	"antigravity":             {Code: "antigravity", Text: "Antigravity", said: "Antigravity"},
	"acp":                     {Code: "acp", Text: "ACP agent", said: "This ACP agent"},
	"process":                 {Code: "command", Text: "A command", said: "This command"},
	config.SessionpipeAdapter: {Code: "watched", Text: "Another app, watched through sessionpipe", said: "This session"},
	config.CustomAdapter:      {Code: "defined_agent", Text: "An agent defined in its configuration", said: "This agent"},
}

type limitPlanAbilities struct {
	SeesLimit  string `json:"seesLimit"`
	SaysReset  string `json:"saysReset"`
	ShowsUsage string `json:"showsUsage"`
	MovesAway  string `json:"movesAway"`
	TakesOver  string `json:"takesOver"`
	ResumesOwn string `json:"resumesOwnSession"`
	Lanes      string `json:"lanes"`
}

func limitsPlaceOf(a config.Agent) limitPlanPlace {
	if p, ok := limitsPlaces[a.Adapter]; ok {
		return p
	}
	return limitPlanPlace{Code: "unknown", Text: "Unknown", said: "This agent"}
}

func limitsAbilitiesOf(a config.Agent) limitPlanAbilities {
	cell := func(row string) string {
		for _, b := range capability.Matrix {
			if b.ID == row {
				switch b.Cells[a.Adapter].Status {
				case capability.Yes:
					return limitsAbilityYes
				case capability.Partial:
					return limitsAbilitySometimes
				}
			}
		}
		return limitsAbilityNo
	}
	out := limitPlanAbilities{SeesLimit: cell("error_classes"), SaysReset: limitsSaysReset(a.Adapter), ShowsUsage: cell("quota"), MovesAway: cell("handoff_source"),
		TakesOver: cell("handoff_target"), ResumesOwn: cell("session_resume"), Lanes: cell("child_awareness")}
	if a.Adapter == "cursor" && !a.Cursor.ACP() || a.Custom != nil && a.Custom.Definition.Errors == nil {
		out.SeesLimit, out.SaysReset, out.MovesAway = limitsAbilityNo, limitsAbilityNo, limitsAbilityNo
	}
	if a.Adapter == config.SessionpipeAdapter && (a.Sessionpipe == nil || a.Sessionpipe.LimitsFile == "") {
		out.SeesLimit, out.SaysReset = limitsAbilityNo, limitsAbilityNo
	}
	return out
}

func limitsSaysReset(adapter string) string {
	if adapter == "cursor" {
		return limitsAbilityNo
	}
	i := slices.IndexFunc(capability.Adapters, func(x capability.Adapter) bool { return x.ID == adapter })
	if i < 0 || !slices.Contains(capability.Adapters[i].Inputs, "ResetsAt") {
		return limitsAbilityNo
	}
	if slices.Contains(capability.Adapters[i].Inputs, "ResetUnknown") {
		return limitsAbilitySometimes
	}
	return limitsAbilityYes
}

func limitsModelName(model string) string {
	switch {
	case strings.HasPrefix(model, "claude-") && !strings.ContainsAny(model, "[]:/@"):
		return ask.ModelLabel(model)
	case strings.HasPrefix(model, "gpt-"):
		words := strings.Split(strings.TrimPrefix(model, "gpt-"), "-")
		for i := range words {
			words[i] = dockCapital(words[i])
		}
		return "GPT-" + strings.Join(words, "-")
	}
	return ""
}

func limitsRole(stateDir string) string {
	role, err := state.LoadLoopRole(stateDir)
	switch {
	case err != nil || role == nil:
		return ""
	case role.Role == state.RoleCoordinator:
		return "coordinator"
	}
	return "other"
}

func (r limitPlanRoute) words() string {
	return limitsWords(r.ProviderName, firstNonEmptyText(r.ModelName, r.Model), r.Effort)
}
