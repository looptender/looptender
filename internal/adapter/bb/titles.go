package bb

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"

	"github.com/looptender/looptender/internal/displayname"
)

func (a *Adapter) SourceTitle(ctx context.Context, source string) string {
	if !childIDPattern.MatchString(source) {
		return ""
	}
	out, err := a.showThread(ctx, source)
	if _, failed := envelopeError(out); failed || err != nil {
		return ""
	}
	var resp struct {
		Thread *struct {
			ID       string `json:"id"`
			Title    string `json:"title"`
			Fallback string `json:"titleFallback"`
		} `json:"thread"`
	}
	if json.Unmarshal(out, &resp) != nil || resp.Thread == nil || resp.Thread.ID != source {
		return ""
	}
	for _, title := range []string{resp.Thread.Title, resp.Thread.Fallback} {
		title = displayname.WithoutContinuation(strings.TrimSpace(title))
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
		return title
	}
	return ""
}
