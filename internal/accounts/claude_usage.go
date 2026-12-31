package accounts

import (
	"encoding/base64"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type ClaudeWindow struct {
	Key, Model  string
	UsedPercent float64
	ResetsAt    *time.Time
}

const claudeWeekPrefix = "seven_day_model_"

func ClaudeModelKey(name string) string {
	if !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return ""
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 36 || strings.ContainsAny(name, "@/\\") || strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return ""
	}
	switch name {
	case "Opus":
		return "seven_day_opus"
	case "Sonnet":
		return "seven_day_sonnet"
	}
	return claudeWeekPrefix + base64.RawURLEncoding.EncodeToString([]byte(name))
}

func ClaudeWindowModel(key string) string {
	switch key {
	case "seven_day_opus":
		return "Opus"
	case "seven_day_sonnet":
		return "Sonnet"
	}
	if encoded, ok := strings.CutPrefix(key, claudeWeekPrefix); ok && len(encoded) <= 48 {
		raw, err := base64.RawURLEncoding.DecodeString(encoded)
		if err == nil && ClaudeModelKey(string(raw)) == key {
			return string(raw)
		}
	}
	return ""
}

func QuotaWindowName(key string) string {
	if model := ClaudeWindowModel(key); model != "" {
		return model + " week"
	}
	return key
}

func ClaudeModelMatches(name, model string) bool {
	normalize := func(s string) string {
		return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }), "-")
	}
	family := normalize(name)
	return family != "" && strings.Contains("-"+normalize(model)+"-", "-"+family+"-")
}

func ClaudeWindows(d *QuotaDetails) []ClaudeWindow {
	var out []ClaudeWindow
	if d == nil {
		return nil
	}
	for _, b := range d.Buckets {
		model := ClaudeWindowModel(b.Key)
		if len(b.Windows) != 1 || model == "" && b.Key != "five_hour" && b.Key != "seven_day" && b.Key != "seven_day_oauth_apps" {
			continue
		}
		w := b.Windows[0]
		out = append(out, ClaudeWindow{Key: b.Key, Model: model, UsedPercent: w.UsedPercent, ResetsAt: w.ResetsAt})
	}
	return out
}
