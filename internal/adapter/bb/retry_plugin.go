package bb

import (
	"context"
	"encoding/json"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

const retryPluginTimeout = 5 * time.Second

const maxRetryPluginOutput = 256 << 10

func (a *Adapter) retryService(ctx context.Context, thread string, turnStartedMs int64, requestKey string) decide.RetryService {
	var s decide.RetryService
	var explain struct {
		Thread     string `json:"threadId"`
		Diagnostic *struct {
			RequestID  string `json:"requestId"`
			ObservedAt *int64 `json:"observedAt"`
			Decision   *struct {
				Kind string `json:"kind"`
			} `json:"decision"`
		} `json:"diagnostic"`
	}
	out, err := a.runBounded(ctx, "provider-retry", "explain", thread, "--json")
	if err != nil || len(out) > maxRetryPluginOutput || json.Unmarshal(out, &explain) != nil || explain.Thread != thread {
		return s
	}
	d := explain.Diagnostic
	if d == nil || d.Decision == nil || d.ObservedAt == nil || (d.Decision.Kind != "decline" && d.Decision.Kind != "retry") {
		return s
	}
	s.DecisionKnown = true
	s.Declined = d.Decision.Kind == "decline"
	sameRequest := requestKey != "" && d.RequestID != "" && requestIDKey(d.RequestID) == requestKey
	s.ForCurrentTurn = sameRequest && turnStartedMs > 0 && *d.ObservedAt >= turnStartedMs && *d.ObservedAt <= a.now().UnixMilli()
	if !s.Declined || !s.ForCurrentTurn {
		return s
	}
	var status struct {
		Retries *[]json.RawMessage `json:"retries"`
	}
	out, err = a.runBounded(ctx, "provider-retry", "status", thread, "--json")
	if err != nil || len(out) > maxRetryPluginOutput || json.Unmarshal(out, &status) != nil || status.Retries == nil {
		return s
	}
	s.PendingKnown, s.Pending = true, len(*status.Retries)
	return s
}

func (a *Adapter) runBounded(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, retryPluginTimeout)
	defer cancel()
	return a.run(ctx, "", args...)
}
