package bb

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/looptender/looptender/internal/adapter"
)

const (
	contextMaxOutput = 64 << 10
	contextMaxWindow = 100_000_000
	contextMaxUsed   = 400_000_000
)

var errContextUnavailable = errors.New("bb context reading unavailable")

func (a *Adapter) ReadContext(ctx context.Context) (adapter.ContextReading, error) {
	out, err := a.run(ctx, "", "thread", "context", a.cfg.Thread, "--json")
	if err != nil || len(out) == 0 || len(out) > contextMaxOutput {
		return adapter.ContextReading{}, errContextUnavailable
	}
	if _, failed := envelopeError(out); failed {
		return adapter.ContextReading{}, errContextUnavailable
	}
	r, err := parseContext(out)
	if err == nil {
		r.Provider = a.providerID
	}
	return r, err
}

func parseContext(out []byte) (adapter.ContextReading, error) {
	var body struct {
		Usage *struct {
			Estimated *bool           `json:"estimated"`
			Window    json.RawMessage `json:"modelContextWindow"`
			Used      json.RawMessage `json:"usedTokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(out, &body) != nil || body.Usage == nil || body.Usage.Estimated == nil {
		return adapter.ContextReading{}, errContextUnavailable
	}
	window, ok := saneInt(body.Usage.Window, 1, contextMaxWindow)
	if !ok {
		return adapter.ContextReading{}, errContextUnavailable
	}
	used, ok := saneInt(body.Usage.Used, 0, contextMaxUsed)
	if !ok {
		return adapter.ContextReading{}, errContextUnavailable
	}
	return adapter.ContextReading{UsedTokens: used, WindowTokens: window, Estimated: *body.Usage.Estimated}, nil
}

func saneInt(raw json.RawMessage, lo, hi int64) (int64, bool) {
	v, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil || v < lo || v > hi {
		return 0, false
	}
	return v, true
}
