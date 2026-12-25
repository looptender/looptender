package nativelane

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const claudeRuleSpecial = ",()*?[]{}!\\#:\"'"

func ClaudeRulePathProblem(p, goos string) string {
	s := p
	if goos == "windows" {
		s = strings.ReplaceAll(s, "\\", "/")
		if len(s) >= 2 && s[1] == ':' {
			s = s[2:]
		}
	}
	if strings.ContainsFunc(s, func(r rune) bool { return claudeRuleSpecialRune(r) || unicode.IsSpace(r) }) {
		return "contains a space, comma, parenthesis, quote, colon, backslash or a glob character (* ? [ ] { } ! #), which a Claude Code allow rule cannot name literally"
	}
	return ""
}

func claudeRuleSpecialRune(r rune) bool {
	return strings.ContainsRune(claudeRuleSpecial, r) || unicode.IsControl(r)
}

func ClaudeCommandPathProblem(p, goos string) string {
	if goos == "windows" {
		return ClaudeRulePathProblem(p, goos)
	}
	if strings.ContainsFunc(p, func(r rune) bool { return claudeRuleSpecialRune(r) || (unicode.IsSpace(r) && r != ' ') }) {
		return "contains a comma, parenthesis, quote, colon, backslash or a glob character (* ? [ ] { } ! #), which a Claude Code allow rule cannot name literally"
	}
	return ""
}

func ClaudeRulePath(p string) string {
	return "//" + strings.TrimPrefix(filepath.ToSlash(p), "/")
}

func ClaudeHandoffRules(outPattern string) []string {
	return []string{"Edit(" + outPattern + "/" + handoffName + ")", "Edit(" + outPattern + "/" + ReportName + ")"}
}

func ClaudeAllLanesOutPattern(stateDir string) string {
	return ClaudeRulePath(Dir(stateDir)) + "/*/" + OutDirName
}

func splitClaudeRules(value string) []string {
	var rules []string
	depth, start := 0, 0
	flush := func(end int) {
		if r := strings.TrimSpace(value[start:end]); r != "" {
			rules = append(rules, r)
		}
	}
	for i, r := range value {
		switch {
		case r == '(':
			depth++
		case r == ')' && depth > 0:
			depth--
		case depth == 0 && (r == ',' || unicode.IsSpace(r)):
			flush(i)
			start = i + utf8.RuneLen(r)
		}
	}
	flush(len(value))
	return rules
}

func ClaudeToolRules(args []string, flags ...string) []string {
	var rules []string
	for i := 0; i < len(args); i++ {
		name, value, joined := strings.Cut(args[i], "=")
		if !slices.Contains(flags, name) {
			continue
		}
		if joined {
			rules = append(rules, splitClaudeRules(value)...)
			continue
		}
		for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			i++
			rules = append(rules, splitClaudeRules(args[i])...)
		}
	}
	return rules
}

func narrowClaudeLaneRules(args []string, handoff, id string) ([]string, error) {
	outDir := filepath.Dir(handoff)
	laneDir := filepath.Dir(outDir)
	lanesDir := filepath.Dir(laneDir)
	if filepath.Base(handoff) != handoffName || filepath.Base(outDir) != OutDirName || filepath.Base(laneDir) != id || filepath.Base(lanesDir) != DirName {
		return args, nil
	}
	wild := ClaudeHandoffRules(ClaudeRulePath(lanesDir) + "/*/" + OutDirName)
	own := ClaudeHandoffRules(ClaudeRulePath(outDir))
	narrow := func(value string) (string, bool) {
		rules := splitClaudeRules(value)
		changed := false
		for i, r := range rules {
			for k := range wild {
				if r == wild[k] {
					rules[i], changed = own[k], true
				}
			}
		}
		if !changed {
			return value, false
		}
		return strings.Join(rules, ","), true
	}
	out := append([]string(nil), args...)
	narrowed := false
	for i := 0; i < len(out); i++ {
		name, value, joined := strings.Cut(out[i], "=")
		if name != "--allowedTools" && name != "--allowed-tools" {
			continue
		}
		if joined {
			if v, ok := narrow(value); ok {
				out[i], narrowed = name+"="+v, true
			}
			continue
		}
		for i+1 < len(out) && !strings.HasPrefix(out[i+1], "-") {
			i++
			if v, ok := narrow(out[i]); ok {
				out[i], narrowed = v, true
			}
		}
	}
	if narrowed {
		if problem := ClaudeRulePathProblem(outDir, runtime.GOOS); problem != "" {
			return nil, fmt.Errorf("native lanes: the lane's handoff folder %s %s", outDir, problem)
		}
	}
	return out, nil
}
