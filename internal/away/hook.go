package away

import (
	"encoding/json"
	"errors"
	"strings"
)

const (
	HookClaude       = "claude-code"
	HookEventTurn    = "turn"
	HookEventStart   = "start"
	hookTimeout      = 5
	hookPromptEvent  = "UserPromptSubmit"
	hookSessionEvent = "SessionStart"
)

var hookEvents = map[string]string{hookPromptEvent: HookEventTurn, hookSessionEvent: HookEventStart}

func hookArguments(event string) string {
	return "away line --hook " + HookClaude + " --event " + event
}

func HookSettings() map[string]any {
	hooks := map[string]any{}
	for name, event := range hookEvents {
		hooks[name] = []any{map[string]any{"hooks": []any{map[string]any{
			"type":    "command",
			"command": "looptender " + hookArguments(event) + " </dev/null 2>/dev/null || true",
			"timeout": hookTimeout,
		}}}}
	}
	return map[string]any{"hooks": hooks}
}

type HookPresence struct {
	Turn, Start, AllOff bool
}

func HookIn(settings []byte) (HookPresence, error) {
	var top *struct {
		AllOff bool `json:"disableAllHooks"`
		Hooks  map[string][]struct {
			Hooks []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
				Async   bool   `json:"async"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if json.Unmarshal(settings, &top) != nil || top == nil {
		return HookPresence{}, errors.New("the settings file could not be read")
	}
	has := func(name string) bool {
		for _, entry := range top.Hooks[name] {
			for _, h := range entry.Hooks {
				if h.Type == "command" && !h.Async && strings.Contains(h.Command, hookArguments(hookEvents[name])) {
					return true
				}
			}
		}
		return false
	}
	return HookPresence{Turn: has(hookPromptEvent), Start: has(hookSessionEvent), AllOff: top.AllOff}, nil
}
