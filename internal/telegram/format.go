package telegram

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/looptender/looptender/internal/displayname"
)

const (
	DefaultDeviceLabel = "the computer running Looptender"

	MaxDeviceLabelRunes = 64
)

var threadSlugPattern = regexp.MustCompile(`^(bb-thr-|thr_)[0-9A-Za-z_-]+$`)

func SanitizeDeviceLabel(label string) string {
	clean := sanitizeInline(strings.Join(strings.Fields(label), " "))
	if clean == "" {
		return ""
	}
	return TruncateRunes(clean, MaxDeviceLabelRunes)
}

func EffectiveDeviceLabel(rec PairingRecord) string {
	if label := SanitizeDeviceLabel(rec.DeviceLabel); label != "" {
		return label
	}
	return DefaultDeviceLabel
}

func RedactLoopName(name string) string {
	clean := sanitizeInline(name)
	if threadSlugPattern.MatchString(clean) {
		return "A loop"
	}
	return clean
}

type AlertSummary struct {
	Device     string
	Loop       string
	Event      string
	Summary    string
	Route      string
	HoldReason string
	At         time.Time
}

func FormatAlert(a AlertSummary) string {
	loop := RedactLoopName(a.Loop)
	if loop == "" {
		loop = "loop"
	}
	event := sanitizeInline(a.Event)
	if event == "" {
		event = "update"
	}
	header := fmt.Sprintf("[%s] %s", event, loop)
	if dev := sanitizeInline(a.Device); dev != "" {
		header += " (" + dev + ")"
	}
	var lines []string
	lines = append(lines, header)
	if summary := maskPaths(sanitizeMultiline(a.Summary)); summary != "" {
		lines = append(lines, summary)
	}
	var meta []string
	if route := maskPaths(sanitizeInline(a.Route)); route != "" {
		meta = append(meta, "route: "+route)
	}
	if hold := maskPaths(sanitizeInline(a.HoldReason)); hold != "" {
		meta = append(meta, "hold: "+hold)
	}
	if !a.At.IsZero() {
		meta = append(meta, a.At.UTC().Format(time.RFC3339))
	}
	if len(meta) > 0 {
		lines = append(lines, strings.Join(meta, " | "))
	}
	return TruncateRunes(strings.Join(lines, "\n"), MaxMessageRunes)
}

func TruncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(r[:maxRunes-1]) + "…"
}

func maskPaths(s string) string {
	masked, _ := displayname.MaskLocalPaths(s)
	return masked
}

func sanitizeInline(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if r == '\n' || r == '\r' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func sanitizeMultiline(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if r == '\r' {
			continue
		}
		if r == '\n' || r == '\t' {
			b.WriteRune(r)
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}
