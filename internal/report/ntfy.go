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

func ntfyLabel(s string, max int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if n == max {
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

func ntfyBody(e Event, source string) []byte {
	body := "Loop: " + ntfyLabel(e.Loop, 120) + "\nDevice label: " + ntfyLabel(source, 120) + "\nEvent: " + eventName(e.Type)
	if e.Type == "away" {
		body += "\nSummary: " + ntfyLabel(e.Text, 400)
	}
	return []byte(body)
}
