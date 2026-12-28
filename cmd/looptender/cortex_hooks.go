package main

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/looptender/looptender/internal/cortexusage"
)

func readClaudeCodeHookPayload(in io.Reader) ([]byte, bool) {
	payload, err := io.ReadAll(io.LimitReader(in, cortexusage.MaxHookPayload+1))
	if err != nil || len(payload) > cortexusage.MaxHookPayload {
		return nil, false
	}
	return payload, true
}

func claudeCodeHookSettings(event, matcher, command string) map[string]any {
	entry := map[string]any{
		"hooks": []any{
			map[string]any{"type": "command", "command": command, "timeout": 10},
		},
	}
	if matcher != "" {
		entry["matcher"] = matcher
	}
	return map[string]any{"hooks": map[string]any{event: []any{entry}}}
}

func routeAccountHookSettings() map[string]any {
	return map[string]any{"hooks": map[string]any{"UserPromptSubmit": []any{map[string]any{"hooks": []any{map[string]any{
		"type":    "command",
		"command": "looptender route-account note --hook " + routeAccountHookClaude + " </dev/null >/dev/null 2>&1 || true",
		"timeout": 5,
		"async":   true,
	}}}}}}
}

func mergeClaudeCodeHookSettings(all ...map[string]any) map[string]any {
	events := map[string]any{}
	for _, settings := range all {
		hooks, _ := settings["hooks"].(map[string]any)
		for event, entries := range hooks {
			list, _ := events[event].([]any)
			more, _ := entries.([]any)
			events[event] = append(list, more...)
		}
	}
	return map[string]any{"hooks": events}
}

func writeClaudeCodeHookSettings(e env, settings map[string]any) int {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(settings); err != nil {
		return exitFailed
	}
	if _, err := e.stdout.Write(b.Bytes()); err != nil {
		return exitFailed
	}
	return exitOK
}

func resolveRegisteredCortexProject(project string, projectSet bool, slug string, slugSet bool) (cortexResolvedProject, error) {
	proj, err := resolveCortexProject(project, projectSet, slug, slugSet)
	if err != nil {
		return cortexResolvedProject{}, err
	}
	if !proj.Registered {
		return cortexResolvedProject{}, safeErr("project is not registered; run looptender cortex init first")
	}
	return proj, nil
}
