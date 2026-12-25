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
	return b.String()
}

func labelOr(label, fallback string) string {
	if label == "" {
		return fallback
	}
	return label
}

func ntfyBody(e Event, source string) []byte {
	body := "Loop: " + labelOr(ntfyLabel(e.Loop, 120), "unspecified")
	if device := ntfyLabel(source, 120); device != "" {
		body += "\nDevice label: " + device
	}
	body += "\nEvent: " + eventName(e.Type)
	if e.Type == "away" {
		body += "\nSummary: " + labelOr(ntfyLabel(e.Text, 400), "unspecified")
	}
	return []byte(body)
}
