package main

// The product behind the cursor adapter and provider ID is now called Grok
// Build. Prose names it grokBuildName at its first mention in a view or
// message and grokBuildShortName after that. Identifiers stay cursor:
// adapter and provider IDs, configuration keys, flags, files and
// environment variables.
const (
	grokBuildName      = "Grok Build (formerly Cursor)"
	grokBuildShortName = "Grok Build"
)

// accountProviderLabel is the display name of a provider ID. An unknown ID
// is shown as it is.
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
