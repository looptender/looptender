package nativelane

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
)

const claudeRuleSpecial = " \t\r\n,()*?[]{}!\\#:\"'"

func ClaudeRulePathProblem(p, goos string) string {
	s := filepath.ToSlash(p)
	if goos == "windows" {
		s = strings.ReplaceAll(s, "\\", "/")
		if len(s) >= 2 && s[1] == ':' {
			s = s[2:]
		}
	}
	for _, r := range s {
		if strings.ContainsRune(claudeRuleSpecial, r) || unicode.IsControl(r) {
			return "contains a space, comma, parenthesis, quote, colon, backslash or a glob character (* ? [ ] { } ! #), which a Claude Code allow rule cannot name literally"
		}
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

func claudeNativeLaneRule(rule string) bool {
	return strings.Contains(filepath.ToSlash(rule), "/"+DirName+"/")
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
			start = i + 1
		}
	}
	flush(len(value))
	return rules
}

func scopeClaudeLaneRules(args []string, outDir string) ([]string, error) {
	out := make([]string, 0, len(args)+2)
	had := false
	for i := 0; i < len(args); i++ {
		name, value, joined := strings.Cut(args[i], "=")
		if name != "--allowedTools" && name != "--allowed-tools" {
			out = append(out, args[i])
			continue
		}
		var values []string
		if joined {
			values = []string{value}
		} else {
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				values = append(values, args[i])
			}
		}
		var kept []string
		for _, v := range values {
			for _, rule := range splitClaudeRules(v) {
				if claudeNativeLaneRule(rule) {
					had = true
					continue
				}
				kept = append(kept, rule)
			}
		}
		if len(kept) > 0 {
			out = append(out, "--allowedTools", strings.Join(kept, ","))
		}
	}
	if !had {
		return out, nil
	}
	if problem := ClaudeRulePathProblem(outDir, runtime.GOOS); problem != "" {
		return nil, fmt.Errorf("native lanes: the lane's handoff folder %s %s", outDir, problem)
	}
	return append(out, "--allowedTools", strings.Join(ClaudeHandoffRules(ClaudeRulePath(outDir)), ",")), nil
}
