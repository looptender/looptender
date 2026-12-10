package cortexrecords

import "strings"

func appliesPattern(entry string) (string, bool) {
	if !strings.HasSuffix(entry, "/*") {
		return "", false
	}
	return strings.TrimSuffix(entry, "*"), true
}

func validAppliesTo(entries []string, own string) bool {
	if entries == nil {
		return true
	}
	if len(entries) == 0 {
		return false
	}
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		if seen[e] || e == own || len(e) > MaxScopeBytes {
			return false
		}
		seen[e] = true
		if prefix, ok := appliesPattern(e); ok {
			if len(prefix) < 2 || !identifier(prefix, MaxScopeBytes) {
				return false
			}
		} else if !identifier(e, MaxScopeBytes) {
			return false
		}
	}
	return true
}

func appliesMatch(entry, scope string) bool {
	if prefix, ok := appliesPattern(entry); ok {
		return len(scope) > len(prefix) && strings.HasPrefix(scope, prefix)
	}
	return entry == scope
}
