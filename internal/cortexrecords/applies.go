package cortexrecords

import "strings"

// An appliesTo entry is a supplied claim that a record also applies to other
// scopes. Each entry is either an exact scope, using the scope identifier
// syntax, or a prefix pattern ending in "/*", such as "example/*", which
// matches every scope that starts with "example/" (at any depth) and nothing
// else. It is never verified applicability and grants no authority.

// appliesPattern reports whether entry is a prefix pattern and returns the
// prefix it matches, including its trailing slash.
func appliesPattern(entry string) (string, bool) {
	if !strings.HasSuffix(entry, "/*") {
		return "", false
	}
	return strings.TrimSuffix(entry, "*"), true
}

// validAppliesTo refuses an empty list, an
// entry that is neither an exact scope nor a "<prefix>/*" pattern (so a bare
// "*", an inner or doubled star, or an empty prefix), a duplicate entry, and
// an entry naming the record's own scope. Absent (nil) is valid. The decoder
// already refuses more than MaxRefsPerRecord entries as input_bound_exceeded.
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

// appliesMatch reports whether one validated appliesTo entry matches scope.
func appliesMatch(entry, scope string) bool {
	if prefix, ok := appliesPattern(entry); ok {
		return len(scope) > len(prefix) && strings.HasPrefix(scope, prefix)
	}
	return entry == scope
}
