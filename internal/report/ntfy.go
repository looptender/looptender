package report

import (
	"strings"
	"unicode"
)

func validNtfyTopic(path string) bool {
	if len(path) < 2 || len(path) > 65 || path[0] != '/' {
		return false
	}
	for _, r := range path[1:] {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func ntfyBody(e Event, source string) []byte {
	label := func(s string) string {
		var b strings.Builder
		n := 0
		for _, r := range s {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				continue
			}
			if n == 120 {
				break
			}
			b.WriteRune(r)
			n++
		}
		if b.Len() == 0 {
			return "unspecified"
		}
		return b.String()
	}
	return []byte("Loop: " + label(e.Loop) + "\nDevice label: " + label(source) + "\nEvent: " + eventName(e.Type))
}
