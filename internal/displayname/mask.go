package displayname

import (
	"regexp"
	"strings"
	"unicode"
)

// Hidden replaces each identifier in display text shown without
// identifiers.
const Hidden = "[hidden]"

// noteShape is one identifier shape masked in display text. lead is
// true when the pattern's first group is the character before the token,
// which is kept. When is set, a match is masked only if it returns true, for
// conditions Go's regexp cannot say (it has no lookaround).
type noteShape struct {
	re   *regexp.Regexp
	lead bool
	when func(string) bool
}

// The identifier shapes masked in display text, in the order they are
// applied: a URL or email address is masked whole before its parts could
// look like a path or an ID, and a path whole before a long code inside it.
var noteIdentifiers = []noteShape{
	// URLs with a scheme, and bare www. hosts.
	{re: regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://\S+|\bwww\.\S+`)},
	// A user name and password before a host, with no scheme
	// (user:pass@host.example): all of it, the user name too.
	{re: regexp.MustCompile(`[A-Za-z0-9._~%+-]+:[^\s@/]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*(:\d{1,5})?(/\S*)?`)},
	// Email addresses.
	{re: regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+`)},
	// UNC paths (\\server\share\a), starting a word or after an opening quote or bracket.
	{re: noteUNCPath, lead: true},
	// Absolute and home paths (/a/b, ~/a, C:\a, \a\b), and the home directory
	// of a named user (~name, ~name/a), starting a word or after an opening
	// quote, bracket or "=".
	// Absolute and home paths, with their spaces: see noteAbsolutePath.
	{re: noteAbsolutePath, lead: true},
	// A percent-encoded path: a word with an encoded separator (%2F or %5C).
	{re: noteEncodedPath},
	// A relative path that reaches out (contains ..) or that names a home
	// directory from its root without the leading slash (Users/, home/, root/).
	// Other relative paths (docs/plan.md) are shown.
	{re: noteRelativePath, lead: true, when: noteReachingPath},
	// IPv6 addresses: bracketed with an optional port, or bare with "::" or
	// eight groups. Clock times (12:30:45) and similar stay.
	{re: regexp.MustCompile(`\[[0-9A-Fa-f:.]*:[0-9A-Fa-f:.]*\](:\d{1,5})?|(?:[0-9A-Fa-f]{0,4}:){2,7}[0-9A-Fa-f]{0,4}`), when: noteIPv6},
	// BB IDs: threads, registrations and loops, projects, environments and
	// hosts.
	{re: regexp.MustCompile(`\b(thr|loop|proj|env|host)_[A-Za-z0-9_-]+`)},
	// IPv4 addresses: exactly four dotted groups of one to three digits, with
	// an optional port. The whole dotted run is matched, so version strings
	// (1.2.3, v0.2.0, 1.2.3.4.5) stay.
	{re: regexp.MustCompile(`\b\d+(\.\d+)+(:\d{1,5})?\b`), when: noteIPv4},
	// Long codes: keys, tokens, hashes and catalog IDs, 20 or more characters
	// with at least one letter and one digit. Long words and long numbers stay.
	{re: regexp.MustCompile(`[A-Za-z0-9_-]{20,}`), when: noteLongCode},
}

var (
	noteUNCPath      = regexp.MustCompile(`(^|[\s"'` + "`" + `(\[{<=,;])(\\\\[^\s"'` + "`" + `)\]}>]+)`)
	noteEncodedPath  = regexp.MustCompile(`[^\s"'` + "`" + `)\]}>]*%(?:2[Ff]|5[Cc])[^\s"'` + "`" + `)\]}>]*`)
	noteRelativePath = regexp.MustCompile(`(^|[\s"'` + "`" + `(\[{<=,;])([^\s"'` + "`" + `)\]}>]*[/\\][^\s"'` + "`" + `)\]}>]*)`)
)

// MaskIdentifiers returns display text with every token shaped like an
// identifier replaced by Hidden, and whether any was. It looks only at
// the shape of tokens; nothing about the note's meaning is read, and no
// decision is made from its text. Sentence punctuation that ends a masked
// token is kept.
func MaskIdentifiers(note string) (string, bool) {
	out := note
	for _, shape := range noteIdentifiers {
		out = shape.re.ReplaceAllStringFunc(out, func(m string) string {
			lead := ""
			if shape.lead {
				if sub := shape.re.FindStringSubmatch(m); sub != nil {
					lead, m = sub[1], sub[2]
				}
			}
			if shape.when != nil && !shape.when(m) {
				return lead + m
			}
			body := strings.TrimRight(m, ".,;:!?")
			if body == "" || body == "/" {
				return lead + m
			}
			return lead + Hidden + m[len(body):]
		})
	}
	return out, out != note
}

func noteIPv4(m string) bool {
	host, _, _ := strings.Cut(m, ":")
	groups := strings.Split(host, ".")
	if len(groups) != 4 {
		return false
	}
	for _, g := range groups {
		if len(g) > 3 {
			return false
		}
	}
	return true
}

func noteLongCode(m string) bool {
	return strings.ContainsAny(m, "0123456789") && strings.IndexFunc(m, unicode.IsLetter) >= 0
}

// noteReachingPath says a relative path should be hidden: it goes up
// (a ".." segment) or its first segment is a home directory root.
func noteReachingPath(m string) bool {
	body := strings.TrimRight(m, ".,;:!?")
	segs := strings.FieldsFunc(body, func(r rune) bool { return r == '/' || r == '\\' })
	if len(segs) == 0 {
		return false
	}
	switch segs[0] {
	case "Users", "home", "root":
		return true
	}
	for _, s := range segs {
		if s == ".." {
			return true
		}
	}
	return false
}

// noteIPv6 says a match is an IPv6 address: bracketed, or with "::", or
// exactly eight groups of one to four hex digits.
func noteIPv6(m string) bool {
	if strings.HasPrefix(m, "[") {
		return strings.Count(m, ":") >= 2
	}
	if strings.Contains(m, "::") {
		return true
	}
	groups := strings.Split(m, ":")
	if len(groups) != 8 {
		return false
	}
	for _, g := range groups {
		if len(g) < 1 || len(g) > 4 {
			return false
		}
	}
	return true
}

// noteAbsolutePath matches an absolute or home path, starting a word or
// after an opening quote or bracket: /a/b, ~/a, C:\a and C:/a (a drive takes
// either slash), \a\b, and ~name or ~name/a for another user's home. A path
// with spaces continues through following words that start with a capital, a
// digit or a bracket, up to two such words before a word that holds a
// separator (C:\Program Files\App\x.exe, /home/u/My Documents/x); words of
// ordinary prose after a path are not taken, so a lower-case word inside a
// path ("Documents and Settings") ends it. Group 1 is the character before.
var noteAbsolutePath = absolutePathRegexp(`\s"'` + "`" + `(\[{<=,;`)

// absolutePathRegexp builds noteAbsolutePath's pattern with the given set of
// characters that may come before a path (a regexp character-class body).
func absolutePathRegexp(leads string) *regexp.Regexp {
	stop := "\\s\"'`)\\]}>"                                                 // characters that end a token
	tok := "[^" + stop + "]+"                                               // the rest of a path word
	word := "(?:[A-Z0-9][^" + stop + "/\\\\]*|\\([^" + stop + "/\\\\]*\\))" // a plain word that may continue a path
	sepWord := "(?:[A-Z0-9]|\\([^" + stop + "]*\\))[^" + stop + "]*[/\\\\][^" + stop + "]*"
	base := "~?/" + tok + "|[A-Za-z]:[\\\\/]" + tok + "|\\\\[A-Za-z0-9._-]+[\\\\/]" + tok
	cont := "(?:(?: " + word + "){0,2} " + sepWord + ")*"
	home := "~[A-Za-z_][A-Za-z0-9._-]*(?:[/\\\\][^" + stop + "]*)?"
	return regexp.MustCompile("(^|[" + leads + "])((?:" + base + ")" + cont + "|" + home + ")")
}
