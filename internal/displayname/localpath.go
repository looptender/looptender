package displayname

import (
	"regexp"
	"strings"
)

const LocalPath = "[path]"

var localPathShapes = []noteShape{
	{re: regexp.MustCompile(`(?i)\bfile:/\S+`)},
	{re: noteUNCPath, lead: true},
	{re: localAbsolutePathRe, lead: true, when: localAbsolutePath},
	{re: noteEncodedPath},
	{re: noteRelativePath, lead: true, when: noteReachingPath},
}

var localAbsolutePathRe = absolutePathRegexp(`\s"'` + "`" + `(\[{<=,;:`)

func MaskLocalPaths(text string) (string, bool) {
	out := text
	for _, shape := range localPathShapes {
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
			return lead + maskedPath(body) + m[len(body):]
		})
	}
	return out, out != text
}

func localAbsolutePath(m string) bool {
	body := strings.TrimRight(m, ".,;:!?")
	if strings.HasPrefix(body, "//") {
		return false
	}
	if !strings.HasPrefix(body, "/") {
		return true
	}
	return strings.ContainsAny(strings.TrimPrefix(body, "/"), `/\`)
}

func maskedPath(path string) string {
	if i := strings.Index(path, "://"); i >= 0 {
		path = path[i+3:]
	}
	segs := strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' })
	if len(segs) < 3 {
		return LocalPath
	}
	base := segs[len(segs)-1]
	dot := strings.LastIndexByte(base, '.')
	if dot <= 0 || dot == len(base)-1 || len(base)-dot > 9 || strings.ContainsAny(base, "%~:") {
		return LocalPath
	}
	for _, r := range base[dot+1:] {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return LocalPath
		}
	}
	return LocalPath + "/" + base
}
