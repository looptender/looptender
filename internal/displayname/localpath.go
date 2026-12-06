package displayname

import (
	"regexp"
	"strings"
)

// LocalPath replaces a local filesystem path in text sent off this computer.
const LocalPath = "[path]"

// The path shapes masked in text that leaves this computer, in the order
// they are applied: a file URL whole, then the shapes MaskIdentifiers uses for
// paths. Web URLs, version strings and other text stay.
var localPathShapes = []noteShape{
	{re: regexp.MustCompile(`(?i)\bfile:/\S+`)},
	{re: noteUNCPath, lead: true},
	// As in MaskIdentifiers, and also glued to a word by a colon
	// (key:/Users/a/b); localAbsolutePath keeps a URL's "//" part.
	{re: localAbsolutePathRe, lead: true, when: localAbsolutePath},
	{re: noteEncodedPath},
	{re: noteRelativePath, lead: true, when: noteReachingPath},
}

var localAbsolutePathRe = absolutePathRegexp(`\s"'` + "`" + `(\[{<=,;:`)

// MaskLocalPaths returns text with each local filesystem path replaced, and
// whether any was: the home directory, thread storage, configuration and any
// other absolute, home-relative (~/a, ~name), Windows, UNC, file URL or
// percent-encoded path, and a relative path that climbs out (..) or starts at
// a home root (Users/, home/). A path that ends in a file name keeps that base
// name ([path]/looptender.yaml) when the file sits at least two directories
// deep, so a reader can still act on it; otherwise the whole path becomes
// LocalPath. A single-segment word such as /status stays, so commands are not
// masked. Like MaskIdentifiers, it reads only the shape of tokens.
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

// localAbsolutePath says an absolute-path match is a path rather than a
// single-segment word such as a chat command (/status) or the "//host/a"
// part of a web URL after its scheme's colon.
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

// maskedPath keeps a path's file name when it has an extension and at least
// two directories above it, and hides the rest.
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
