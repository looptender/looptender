package bb

import (
	"encoding/json"
	"regexp"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

type loggedRequest struct {
	Seq    int64  `json:"seq"`
	Key    string `json:"key,omitempty"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

type loggedTurn struct {
	Request loggedRequest `json:"request,omitzero"`
	Start   int64         `json:"start"`
}

var (
	exactModelName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/\[\]-]{0,79}$`)
	exactEffortName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
)

func (c *Cursor) logTurn(e event) {
	switch e.Type {
	case "client/turn/requested":
		c.NextRequest = readRequest(e)
	case "turn/started":
		c.LastTurn = &loggedTurn{Start: e.Seq}
		if c.NextRequest != nil {
			c.LastTurn.Request = *c.NextRequest
		}
		c.NextRequest = nil
	}
}

func readRequest(e event) *loggedRequest {
	r := &loggedRequest{Seq: e.Seq, Key: requestKey(e)}
	var d struct {
		Execution struct {
			Model  string `json:"model"`
			Effort string `json:"reasoningLevel"`
		} `json:"execution"`
	}
	if json.Unmarshal(e.Data, &d) != nil {
		return r
	}
	if exactModelName.MatchString(d.Execution.Model) {
		r.Model = d.Execution.Model
	}
	if exactEffortName.MatchString(d.Execution.Effort) {
		r.Effort = d.Execution.Effort
	}
	return r
}

func (c Cursor) failedTurn() decide.LaneFailure {
	t := c.LastTurn
	if t == nil || t.Request.Key == "" || c.Error == nil || c.Error.Seq <= t.Start || c.Error.WillRetry || c.TurnStartSeq != t.Start {
		return decide.LaneFailure{}
	}
	f := decide.LaneFailure{Turn: decide.FailedTurn{Request: t.Request.Key, Start: t.Start, Error: c.Error.Seq}, Class: c.Error.Class, Model: t.Request.Model, Effort: t.Request.Effort, At: c.Error.At}
	if n := c.NextRequest; n != nil {
		if n.Seq > c.Error.Seq {
			return decide.LaneFailure{}
		}
		if n.Model != f.Model || n.Effort != f.Effort {
			f.Model, f.Effort = "", ""
		}
	}
	return f
}

func blockedWindows(raw json.RawMessage) []sharedLimit {
	var d struct {
		RateLimits struct {
			Status        string  `json:"status"`
			ReachedReason *string `json:"reachedReason"`
			Windows       []struct {
				Status      string `json:"status"`
				ResetsAtMs  int64  `json:"resetsAtMs"`
				ProviderKey string `json:"providerKey"`
				Label       string `json:"label"`
			} `json:"windows"`
		} `json:"rateLimits"`
	}
	if json.Unmarshal(raw, &d) != nil || d.RateLimits.Status != "blocked" {
		return nil
	}
	var out []sharedLimit
	named := false
	for _, w := range d.RateLimits.Windows {
		if w.Status != "blocked" {
			continue
		}
		l := sharedLimit{Window: decide.CleanLimitWindow(w.ProviderKey, w.Label, "")}
		if w.ResetsAtMs > 0 {
			l.ResetsAt = time.UnixMilli(w.ResetsAtMs).UTC()
		}
		if l.Window.AllModels() || l.Window.Model() != "" {
			named = true
			out = append(out, l)
		}
	}
	if r := d.RateLimits.ReachedReason; r != nil && !named {
		_, at, _, _ := rateLimits(raw)
		if w := decide.CleanLimitWindow("", "", *r); w.AllModels() || w.Model() != "" {
			out = append(out, sharedLimit{ResetsAt: at.UTC(), Window: w})
		}
	}
	return out
}

func (c Cursor) blockedLimits() []decide.BlockedLimit {
	if !c.Blocked {
		return nil
	}
	list := c.BlockedWindows
	if list == nil {
		list = append(list, sharedLimit{ResetsAt: c.ResetsAt, Window: c.Window})
		if c.SharedLimit != nil {
			list = append(list, *c.SharedLimit)
		}
	}
	var out []decide.BlockedLimit
	for _, l := range list {
		out = append(out, decide.BlockedLimit{Window: l.Window, ResetsAt: l.ResetsAt, At: c.LimitAt})
	}
	return out
}
