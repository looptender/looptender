package bb

import (
	"context"
	"encoding/json"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

type optionsResponse struct {
	Thread *struct {
		Status     string `json:"status"`
		Provider   string `json:"providerId"`
		Queued     int    `json:"queuedMessageCount"`
		Background int    `json:"activeBackgroundAgentCount"`
		ArchivedAt any    `json:"archivedAt"`
		DeletedAt  any    `json:"deletedAt"`
	} `json:"thread"`
	Options *struct {
		Model      string `json:"model"`
		Reasoning  string `json:"reasoningLevel"`
		Permission string `json:"permissionMode"`
	} `json:"executionOptions"`
}

func (a *Adapter) ThreadOptions(ctx context.Context) decide.ThreadOptions {
	out, err := a.showThread(ctx, a.cfg.Thread)
	if err != nil {
		return decide.ThreadOptions{}
	}
	if _, failed := envelopeError(out); failed {
		return decide.ThreadOptions{}
	}
	var resp optionsResponse
	if json.Unmarshal(out, &resp) != nil || resp.Thread == nil || resp.Thread.ArchivedAt != nil || resp.Thread.DeletedAt != nil {
		return decide.ThreadOptions{}
	}
	t := resp.Thread
	o := decide.ThreadOptions{
		Read:       true,
		State:      adapter.ParseState(t.Status),
		Queued:     t.Queued,
		Background: t.Background,
		Provider:   t.Provider,
	}
	if resp.Options != nil {
		o.OptionsKnown = true
		o.Model, o.Reasoning, o.Permission = resp.Options.Model, resp.Options.Reasoning, resp.Options.Permission
	}
	return o
}

func (a *Adapter) SwitchInPlace(ctx context.Context, want decide.InPlaceWant) decide.InPlaceVerdict {
	before := a.ThreadOptions(ctx)
	if v := decide.InPlaceBefore(want, before); v != decide.InPlaceReady {
		return v
	}
	args := []string{"thread", "update", a.cfg.Thread, "--json"}
	if want.Model != "" {
		args = append(args, "--model", want.Model)
	}
	if want.Reasoning != "" {
		args = append(args, "--reasoning-level", want.Reasoning)
	}
	out, _ := a.run(ctx, "", args...)
	_, refused := envelopeError(out)
	return decide.InPlaceAfter(want, before, refused, a.ThreadOptions(ctx))
}

var (
	_ adapter.InPlaceSwitcher     = (*Adapter)(nil)
	_ adapter.ThreadOptionsReader = (*Adapter)(nil)
)
