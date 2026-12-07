package bb

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
)

var inheritedTitle = regexp.MustCompile(`^From “(.*)” · keepgoing: .+ \(continued, [a-f0-9]{8}\)$`)

func (a *Adapter) ContinuationTitle(ctx context.Context, source, fallback string) string {
	if !childIDPattern.MatchString(source) {
		return fallback
	}
	out, err := a.run(ctx, "", "thread", "show", source, "--json")
	if _, failed := envelopeError(out); failed || err != nil {
		return fallback
	}
	var resp struct {
		Thread *struct {
			ID       string `json:"id"`
			Title    string `json:"title"`
			Fallback string `json:"titleFallback"`
		} `json:"thread"`
	}
	if json.Unmarshal(out, &resp) != nil || resp.Thread == nil || resp.Thread.ID != source {
		return fallback
	}
	for _, title := range []string{resp.Thread.Title, resp.Thread.Fallback} {
		title = strings.TrimSpace(title)
		if parts := inheritedTitle.FindStringSubmatch(title); parts != nil {
			title = parts[1]
		}
		if title == "" || strings.HasPrefix(title, "Continue from ") || strings.HasPrefix(title, "keepgoing: ") || strings.HasPrefix(title, "From “") {
			continue
		}
		if strings.ContainsFunc(title, unicode.IsControl) {
			continue
		}
		runes := []rune(title)
		if len(runes) > 120 {
			title = string(runes[:120]) + "…"
		}
		return "From “" + title + "” · " + fallback
	}
	return fallback
}
