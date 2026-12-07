package main

const (
	grokBuildName      = "Grok Build (formerly Cursor)"
	grokBuildShortName = "Grok Build"
)

func accountProviderLabel(provider string) string {
	switch provider {
	case "claude-code":
		return "Claude Code"
	case "codex":
		return "Codex"
	case "antigravity":
		return "Antigravity"
	case "cursor":
		return grokBuildName
	default:
		return provider
	}
}
