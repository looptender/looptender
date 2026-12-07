package state

import (
	"regexp"
	"strings"
	"unicode"
)

var providerWords = map[string]bool{
	"claude": true, "anthropic": true, "opus": true, "sonnet": true, "haiku": true, "fable": true,
	"openai": true, "gpt": true, "codex": true, "o1": true, "o3": true, "o4": true,
	"gemini": true, "antigravity": true, "neon": true, "cursor": true, "grok": true, "xai": true,
	"llama": true, "mistral": true, "deepseek": true, "qwen": true, "ultra": true,
}

var effortWords = map[string]bool{
	"low": true, "medium": true, "high": true, "xhigh": true, "max": true, "fast": true, "thinking": true,
	"code": true, "model": true, "effort": true, "reasoning": true, "mini": true, "pro": true,
	"v": true, "gen": true, "generation": true, "conversation": true, "thread": true,
}

var (
	countWord     = regexp.MustCompile(`^(v|gen)?\d+(\.\d+)*(st|nd|rd|th|x)?$`)
	ordinal       = regexp.MustCompile(`^\d+(st|nd|rd|th)$`)
	qualifierSeps = []string{" · ", " - ", " – ", " — ", " | "}
)

func DisplayNameFromTitle(title string, labels []string) (name string, trimmed bool) {
	title = CleanLaneTitle(title)
	extra := map[string]bool{}
	for _, l := range labels {
		for _, w := range routeTokens(l) {
			extra[w] = true
		}
	}
	name = title
	for {
		rest, q, ok := trailingQualifier(name)
		if !ok || !routeQualifier(q, extra) {
			break
		}
		name = strings.TrimSpace(rest)
	}
	if name == "" {
		return title, false
	}
	return name, name != title
}

func trailingQualifier(s string) (rest, q string, ok bool) {
	if end := len(s) - 1; end > 0 && (s[end] == ')' || s[end] == ']') {
		open, close := byte('('), s[end]
		if close == ']' {
			open = '['
		}
		depth := 0
		for i := end; i >= 0; i-- {
			switch s[i] {
			case close:
				depth++
			case open:
				depth--
			}
			if depth == 0 {
				if i > 0 && s[i-1] == ' ' {
					return s[:i], s[i+1 : end], true
				}
				return "", "", false
			}
		}
		return "", "", false
	}
	at, sep := -1, ""
	for _, x := range qualifierSeps {
		if i := strings.LastIndex(s, x); i > at {
			at, sep = i, x
		}
	}
	if at < 0 {
		return "", "", false
	}
	return s[:at], s[at+len(sep):], true
}

func routeQualifier(q string, extra map[string]bool) bool {
	toks := routeTokens(q)
	if len(toks) == 0 {
		return false
	}
	named, counted := false, false
	for i, w := range toks {
		w = strings.Trim(w, ".")
		switch {
		case providerWords[w] || extra[w]:
			named = true
		case countWord.MatchString(w) || effortWords[w]:
			if (w == "conversation" || w == "thread" || w == "generation") && i > 0 && ordinal.MatchString(toks[i-1]) {
				counted = true
			}
		default:
			return false
		}
	}
	return named || counted
}

func routeTokens(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.'
	})
}
