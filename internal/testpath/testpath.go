package testpath

import (
	"encoding/json"
	"regexp"
	"runtime"
	"strings"
)

func Abs(slash string) string { return absFor(runtime.GOOS, slash) }

func InText(text string, roots ...string) string { return inTextFor(runtime.GOOS, text, roots...) }

func absFor(goos, slash string) string {
	if !strings.HasPrefix(slash, "/") {
		panic("testpath: " + slash + " does not start with a slash")
	}
	if goos != "windows" {
		return slash
	}
	return `C:` + strings.ReplaceAll(slash, "/", `\`)
}

func inTextFor(goos, text string, roots ...string) string {
	for _, root := range roots {
		path := regexp.MustCompile(`(^|[\s"'\[{(,=])(` + regexp.QuoteMeta(root) + `[^\s"',\]})]*)`)
		text = path.ReplaceAllStringFunc(text, func(found string) string {
			at := strings.Index(found, root)
			if rest := found[at+len(root):]; rest != "" && rest[0] != '/' {
				return found
			}
			abs := absFor(goos, found[at:])
			if found[:at] == `"` {
				abs = strings.ReplaceAll(abs, `\`, `\\`)
			}
			return found[:at] + abs
		})
	}
	return text
}

func InJSON(path string) string {
	b, err := json.Marshal(path)
	if err != nil {
		panic(err)
	}
	return string(b[1 : len(b)-1])
}

func Named(text, path string) bool {
	return strings.Contains(text, path) || strings.Contains(text, InJSON(path))
}
