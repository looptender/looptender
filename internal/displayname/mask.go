package displayname

import (
	"regexp"
	"strings"
	"unicode"
)

const Hidden = "[hidden]"

type noteShape struct {
	re   *regexp.Regexp
	lead bool
	when func(string) bool
}

var noteIdentifiers = []noteShape{
	{re: regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://\S+|\bwww\.\S+`)},
	{re: regexp.MustCompile(`[A-Za-z0-9._~%+-]+:[^\s@/]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*(:\d{1,5})?(/\S*)?`)},
	{re: regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+`)},
	{re: noteUNCPath, lead: true},
	{re: noteAbsolutePath, lead: true},
	{re: noteEncodedPath},
	{re: noteRelativePath, lead: true, when: noteReachingPath},
	{re: regexp.MustCompile(`\[[0-9A-Fa-f:.]*:[0-9A-Fa-f:.]*\](:\d{1,5})?|(?:[0-9A-Fa-f]{0,4}:){2,7}(?:(?:\d{1,3}\.){3}\d{1,3}|[0-9A-Fa-f]{0,4})`), when: noteIPv6},
	{re: regexp.MustCompile(`\b(thr|loop|proj|env|host)_[A-Za-z0-9_-]+`)},
	{re: regexp.MustCompile(`\b\d+(\.\d+)+(:\d{1,5})?\b`), when: noteIPv4},
	{re: regexp.MustCompile(`[A-Za-z0-9_-]{20,}`), when: noteLongCode},
}

var (
	noteUNCPath      = regexp.MustCompile(`(^|[\s"'` + "`" + `(\[{<=,;])(\\\\[^\s"'` + "`" + `)\]}>]+)`)
	noteEncodedPath  = regexp.MustCompile(`[^\s"'` + "`" + `)\]}>]*%(?:2[Ff]|5[Cc])[^\s"'` + "`" + `)\]}>]*`)
	noteRelativePath = regexp.MustCompile(`(^|[\s"'` + "`" + `(\[{<=,;])([^\s"'` + "`" + `)\]}>]*[/\\][^\s"'` + "`" + `)\]}>]*)`)
)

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

func noteIPv6(m string) bool {
	if strings.HasPrefix(m, "[") {
		return strings.Count(m, ":") >= 2
	}
	if strings.Contains(m, "::") {
		return true
	}
	groups := strings.Split(m, ":")
	want := 8
	if last := len(groups) - 1; strings.Contains(groups[last], ".") {
		groups, want = groups[:last], 6
	}
	if len(groups) != want {
		return false
	}
	for _, g := range groups {
		if len(g) < 1 || len(g) > 4 {
			return false
		}
	}
	return true
}

var noteAbsolutePath = absolutePathRegexp(`\s"'` + "`" + `(\[{<=,;`)

func absolutePathRegexp(leads string) *regexp.Regexp {
	stop := "\\s\"'`)\\]}>"
	tok := "[^" + stop + "]+"
	word := "(?:[A-Z0-9][^" + stop + "/\\\\]*|\\([^" + stop + "/\\\\]*\\))"
	sepWord := "(?:[A-Z0-9]|\\([^" + stop + "]*\\))[^" + stop + "]*[/\\\\][^" + stop + "]*"
	base := "~?/" + tok + "|[A-Za-z]:[\\\\/]" + tok + "|\\\\[A-Za-z0-9._-]+[\\\\/]" + tok
	cont := "(?:(?: " + word + "){0,2} " + sepWord + ")*"
	home := "~[A-Za-z_][A-Za-z0-9._-]*(?:[/\\\\][^" + stop + "]*)?"
	return regexp.MustCompile("(^|[" + leads + "])((?:" + base + ")" + cont + "|" + home + ")")
}
