package config

import (
	"regexp"
	"strings"
)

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
