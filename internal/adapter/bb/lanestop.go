package bb

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

func (a *Adapter) LaneRoot() string { return a.cfg.Thread }

const laneListMax = 200

func (a *Adapter) LaneChildren(ctx context.Context, parent string, max int) ([]adapter.LaneInfo, int, error) {
	if !childIDPattern.MatchString(parent) {
		return nil, 0, errors.New("bb: not a thread ID")
	}
	out, err := a.run(ctx, "", "thread", "list", "--parent-thread", parent, "--include-hidden", "--json")
	if err != nil || ctx.Err() != nil {
		return nil, 0, laneError(out, err, ctx)
	}
	var listed []struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(out, &listed) != nil || listed == nil || len(listed) > laneListMax {
		return nil, 0, &adapter.LaneStopError{Class: "listing_unreadable", Err: errors.New("bb thread list: not a bounded array")}
	}
	var kids []adapter.LaneInfo
	seen, notChecked := map[string]bool{}, 0
	for _, l := range listed {
		if seen[l.ID] || l.ID == parent || l.ID == a.cfg.Thread {
			continue
		}
		seen[l.ID] = true
		if len(kids) >= max || ctx.Err() != nil {
			notChecked++
			continue
		}
		info, gone := a.showLane(ctx, l.ID, parent)
		if !gone {
			kids = append(kids, info)
		}
	}
	return kids, notChecked, nil
}

func (a *Adapter) showLane(ctx context.Context, id, parent string) (info adapter.LaneInfo, gone bool) {
	info = adapter.LaneInfo{ID: id}
	if !childIDPattern.MatchString(id) {
		return info, false
	}
	out, err := a.showThread(ctx, id)
	if code, bad := envelopeError(out); bad {
		return info, code == "thread_not_found"
	}
	if err != nil || ctx.Err() != nil {
		return info, false
	}
	var resp struct {
		Thread *struct {
			ID         string          `json:"id"`
			Parent     json.RawMessage `json:"parentThreadId"`
			Status     string          `json:"status"`
			Queued     int             `json:"queuedMessageCount"`
			ArchivedAt *int64          `json:"archivedAt"`
			DeletedAt  *int64          `json:"deletedAt"`
		} `json:"thread"`
	}
	if json.Unmarshal(out, &resp) != nil || resp.Thread == nil || resp.Thread.ID != id {
		return info, false
	}
	t := resp.Thread
	var p *string
	if len(t.Parent) == 0 || json.Unmarshal(t.Parent, &p) != nil {
		return info, false
	}
	if p == nil || *p != parent || t.ArchivedAt != nil || t.DeletedAt != nil {
		return info, true
	}
	info.Verified, info.Status, info.Queued = true, t.Status, max(0, t.Queued)
	return info, false
}

func (a *Adapter) StopLane(ctx context.Context, id string) error {
	if !childIDPattern.MatchString(id) || id == a.cfg.Thread {
		return &adapter.LaneStopError{Class: "not_a_lane", Err: errors.New("bb: refused to stop a thread that is not a lane")}
	}
	out, err := a.run(ctx, "", "thread", "stop", id, "--json")
	if code, ok := envelopeError(out); ok {
		return &adapter.LaneStopError{Class: safeCode(code), Err: errors.New("bb thread stop: " + safeCode(code))}
	}
	if err != nil || ctx.Err() != nil {
		return laneError(out, err, ctx)
	}
	return nil
}

func (a *Adapter) CancelLaneRetry(ctx context.Context, id string) (bool, error) {
	if !childIDPattern.MatchString(id) || id == a.cfg.Thread {
		return false, &adapter.LaneStopError{Class: "not_a_lane", Err: errors.New("bb: refused a thread that is not a lane")}
	}
	return a.cancelRetry(ctx, id)
}

func (a *Adapter) LaneOptions(ctx context.Context, id string) decide.ThreadOptions {
	info, _ := a.showLane(ctx, id, a.cfg.Thread)
	return decide.ThreadOptions{Read: info.Verified, State: adapter.ParseState(info.Status), Queued: info.Queued}
}

func noRetryPlugin(err error) bool {
	var e *adapter.LaneStopError
	return errors.As(err, &e) && slices.Contains([]string{"unknown_command", "unknown_plugin_command", "command_not_found"}, e.Class)
}

func (a *Adapter) CancelProviderRetry(ctx context.Context) (bool, error) {
	return a.cancelRetry(ctx, a.cfg.Thread)
}

func (a *Adapter) PendingProviderRetries(ctx context.Context) (adapter.ProviderRetries, error) {
	return a.pendingRetries(ctx, a.cfg.Thread)
}

func (a *Adapter) pendingRetries(ctx context.Context, id string) (adapter.ProviderRetries, error) {
	var none adapter.ProviderRetries
	out, err := a.runBounded(ctx, "provider-retry", "status", id, "--json")
	if code, ok := envelopeError(out); ok {
		return none, &adapter.LaneStopError{Class: safeCode(code), Err: errors.New("bb provider-retry status: " + safeCode(code))}
	}
	if err != nil || ctx.Err() != nil {
		return none, laneError(out, err, ctx)
	}
	var status struct {
		Retries *[]struct {
			Thread string          `json:"threadId"`
			SendAt json.RawMessage `json:"sendAt"`
		} `json:"retries"`
	}
	unreadable := &adapter.LaneStopError{Class: "unreadable", Err: errors.New("bb provider-retry status: unreadable result")}
	if len(out) > maxRetryPluginOutput || json.Unmarshal(out, &status) != nil || status.Retries == nil {
		return none, unreadable
	}
	pending := adapter.ProviderRetries{Count: len(*status.Retries)}
	for i, r := range *status.Retries {
		if r.Thread != "" && r.Thread != id {
			return none, unreadable
		}
		at := retryTime(r.SendAt)
		if i == 0 || at.Before(pending.NextAt) {
			pending.NextAt = at
		}
	}
	return pending, nil
}

func retryTime(raw json.RawMessage) time.Time {
	var ms int64
	if json.Unmarshal(raw, &ms) == nil && ms > 0 {
		return time.UnixMilli(ms).UTC()
	}
	var at time.Time
	if json.Unmarshal(raw, &at) == nil {
		return at.UTC()
	}
	return time.Time{}
}

func (a *Adapter) cancelRetry(ctx context.Context, id string) (bool, error) {
	out, err := a.run(ctx, "", "provider-retry", "cancel", id, "--json")
	if code, ok := envelopeError(out); ok {
		switch code {
		case "no_pending_retry":
			return false, nil
		case "unknown_command", "unknown_plugin_command", "command_not_found":
			return false, adapter.ErrUnsupported{Op: "provider retry cancel"}
		}
		return false, &adapter.LaneStopError{Class: safeCode(code), Err: errors.New("bb provider-retry cancel: " + safeCode(code))}
	}
	if err != nil || ctx.Err() != nil {
		return false, laneError(out, err, ctx)
	}
	var res struct {
		OK     *bool  `json:"ok"`
		Thread string `json:"threadId"`
	}
	if json.Unmarshal(out, &res) != nil || res.OK == nil || !*res.OK || res.Thread != id {
		return false, &adapter.LaneStopError{Class: "unreadable", Err: errors.New("bb provider-retry cancel: unreadable result")}
	}
	return true, nil
}

const laneQueueMax = 50

var queuedIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func (a *Adapter) DeleteLaneQueue(ctx context.Context, id string) (int, error) {
	if !childIDPattern.MatchString(id) || id == a.cfg.Thread {
		return 0, &adapter.LaneStopError{Class: "not_a_lane", Err: errors.New("bb: refused a thread that is not a lane")}
	}
	out, err := a.run(ctx, "", "thread", "queue", "list", id, "--json")
	if err != nil || ctx.Err() != nil {
		return 0, laneError(out, err, ctx)
	}
	var rows []struct {
		ID     string `json:"id"`
		Thread string `json:"threadId"`
	}
	if json.Unmarshal(out, &rows) != nil || rows == nil || len(rows) > laneQueueMax {
		return 0, &adapter.LaneStopError{Class: "queue_unreadable", Err: errors.New("bb thread queue list: not a bounded array")}
	}
	deleted := 0
	for _, r := range rows {
		if (r.Thread != "" && r.Thread != id) || !queuedIDPattern.MatchString(r.ID) {
			return deleted, &adapter.LaneStopError{Class: "queue_unreadable", Err: errors.New("bb thread queue list: a row that is not this lane's")}
		}
		out, err := a.run(ctx, "", "thread", "queue", "delete", id, r.ID, "--json")
		if code, ok := envelopeError(out); ok {
			if code == "queued_message_not_found" || code == "not_found" {
				continue
			}
			return deleted, &adapter.LaneStopError{Class: safeCode(code), Err: errors.New("bb thread queue delete: " + safeCode(code))}
		}
		if err != nil || ctx.Err() != nil {
			return deleted, laneError(out, err, ctx)
		}
		deleted++
	}
	return deleted, nil
}

func laneError(out []byte, err error, ctx context.Context) error {
	if code, ok := envelopeError(out); ok {
		return &adapter.LaneStopError{Class: safeCode(code), Err: errors.New("bb: " + safeCode(code))}
	}
	if errors.Is(err, errStopped) || ctx.Err() != nil {
		return &adapter.LaneStopError{Class: "timeout", Err: errors.New("bb command stopped at its time limit")}
	}
	if err == nil {
		err = errors.New("no result")
	}
	return &adapter.LaneStopError{Class: "failed", Err: err}
}

var codePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

func safeCode(code string) string {
	if codePattern.MatchString(code) {
		return code
	}
	return "error"
}

var (
	_ adapter.LaneStopper           = (*Adapter)(nil)
	_ adapter.ProviderRetryReleaser = (*Adapter)(nil)
)
