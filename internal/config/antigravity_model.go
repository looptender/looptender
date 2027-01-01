package config

import (
	"regexp"
	"strings"
)

const AntigravityModeError = "antigravity.mode must be default, accept-edits or plan"

func ValidAntigravityMode(mode string) bool {
	return mode == "default" || mode == "accept-edits" || mode == "plan"
}

func (a Antigravity) ModeDescription() string {
	if a.Mode == "" {
		return "antigravity.mode is not set. The mode from your own agy settings applies."
	}
	text := "antigravity.mode: " + a.Mode
	if a.Mode == "accept-edits" {
		text += " (file edits only, commands still ask unless your own rules allow them)"
	}
	return text
}

var antigravityOptionRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,79}$`)

const AntigravityOpusRefusal = "Opus is not used on Antigravity: its third-party quota is too small to keep a loop going; run Opus on Claude Code"

func ValidAntigravityOption(v string) bool { return antigravityOptionRE.MatchString(v) }

func AntigravityOpusModel(model string) bool {
	return strings.Contains(strings.ToLower(model), "opus")
}

func AntigravityModelFamily(model string) string {
	m := strings.ToLower(model)
	switch {
	case !ValidAntigravityOption(m):
		return ""
	case strings.HasPrefix(m, "gemini-"):
		return "gemini"
	case strings.HasPrefix(m, "claude-"), strings.HasPrefix(m, "gpt-"):
		return "3p"
	}
	return ""
}
