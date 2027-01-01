package bb

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

type queueRow struct {
	ID        string `json:"id"`
	Thread    string `json:"threadId"`
	State     string `json:"state"`
	SendAt    *int64 `json:"sendAt"`
	WaitingOn *struct {
		Kind string `json:"kind"`
	} `json:"waitingOn"`
	Payload *struct {
		Kind   string `json:"kind"`
		Reason string `json:"reason"`
	} `json:"payload"`
}

func (r queueRow) read() decide.QueuedRow {
	row := decide.QueuedRow{ID: r.ID, State: r.State, SendAt: millis(r.SendAt)}
	if r.Payload != nil {
		row.Retry, row.Reason = r.Payload.Kind != "inline", r.Payload.Reason
	}
	if r.WaitingOn != nil {
		row.WaitingOn = r.WaitingOn.Kind
	}
	return row
}

func (a *Adapter) queueRows(ctx context.Context, id string) ([]queueRow, error) {
	out, err := a.run(ctx, "", "thread", "queue", "list", id, "--json")
	if code, ok := envelopeError(out); ok && (code == "unknown_command" || code == "command_not_found") {
		return nil, adapter.ErrUnsupported{Op: "thread queue"}
	}
	if err != nil || ctx.Err() != nil {
		return nil, laneError(out, err, ctx)
	}
	var rows []queueRow
	if json.Unmarshal(out, &rows) != nil || rows == nil || len(rows) > laneQueueMax {
		return nil, &adapter.LaneStopError{Class: "queue_unreadable", Err: errors.New("bb thread queue list: not a bounded array")}
	}
	for _, r := range rows {
		if r.Thread != "" && r.Thread != id || !queuedIDPattern.MatchString(r.ID) {
			return nil, &adapter.LaneStopError{Class: "queue_unreadable", Err: errors.New("bb thread queue list: a row that is not this thread's")}
		}
	}
	return rows, nil
}

func (a *Adapter) ownRetry(ctx context.Context, id string) (decide.RetryOwner, decide.QueuedRow, int, error) {
	rows, err := a.queueRows(ctx, id)
	if err != nil {
		return decide.RetryUnproven, decide.QueuedRow{}, 0, err
	}
	var e decide.RetryEvidence
	retry := false
	var latest time.Time
	unknown := false
	for _, r := range rows {
		row := r.read()
		if row.SendAt.After(latest) {
			latest = row.SendAt
		}
		unknown = unknown || r.Payload == nil
		retry = retry || row.Retry
		e.Rows = append(e.Rows, row)
	}
	if unknown {
		return decide.RetryUnproven, decide.QueuedRow{SendAt: latest}, len(rows), nil
	}
	if retry {
		a.failedTurn(ctx, id, &e)
		if e.AcceptanceKnown && e.InputAccepted {
			a.retryDecision(ctx, id, &e)
		}
	}
	owner, row := decide.OwnRetry(e)
	return owner, row, len(rows), nil
}

func (a *Adapter) OwnRetry(ctx context.Context) (adapter.OwnRetry, error) {
	return a.readOwnRetry(ctx, a.cfg.Thread)
}

func (a *Adapter) CancelOwnRetry(ctx context.Context, read adapter.OwnRetry) (bool, error) {
	return a.cancelReadRetry(ctx, a.cfg.Thread, read)
}

func (a *Adapter) CancelLaneOwnRetry(ctx context.Context, id string, read adapter.OwnRetry) (bool, error) {
	if !childIDPattern.MatchString(id) || id == a.cfg.Thread {
		return false, &adapter.LaneStopError{Class: "not_a_lane", Err: errors.New("bb: refused a thread that is not a lane")}
	}
	return a.cancelReadRetry(ctx, id, read)
}

func (a *Adapter) readOwnRetry(ctx context.Context, id string) (adapter.OwnRetry, error) {
	owner, row, queued, err := a.ownRetry(ctx, id)
	return adapter.OwnRetry{Owner: owner, ID: row.ID, SendAt: row.SendAt, Queued: queued}, err
}

func (a *Adapter) cancelReadRetry(ctx context.Context, id string, read adapter.OwnRetry) (bool, error) {
	owner, row, queued, err := a.ownRetry(ctx, id)
	now := adapter.OwnRetry{Owner: owner, ID: row.ID, SendAt: row.SendAt, Queued: queued}
	if err != nil || !now.Only() || now != read {
		return false, err
	}
	_, same, rows, err := a.queuedStill(ctx, id, row)
	if err != nil || !same || rows != 1 {
		return false, err
	}
	return a.deleteQueued(ctx, id, read.ID)
}

func millis(ms *int64) time.Time {
	if ms == nil || *ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(*ms).UTC()
}

func (a *Adapter) failedTurn(ctx context.Context, id string, e *decide.RetryEvidence) {
	var shown struct {
		Thread *struct {
			ID         string `json:"id"`
			FailedTurn *struct {
				Request  string `json:"turnRequestId"`
				Accepted *bool  `json:"inputAccepted"`
			} `json:"failedTurn"`
		} `json:"thread"`
	}
	out, err := a.showThread(ctx, id)
	if err != nil || json.Unmarshal(out, &shown) != nil || shown.Thread == nil || shown.Thread.ID != id {
		return
	}
	if f := shown.Thread.FailedTurn; f != nil && f.Accepted != nil {
		e.FailedRequest, e.AcceptanceKnown, e.InputAccepted = f.Request, true, *f.Accepted
	}
}

func (a *Adapter) retryDecision(ctx context.Context, id string, e *decide.RetryEvidence) {
	var explain struct {
		Thread     string `json:"threadId"`
		Diagnostic *struct {
			Request  string `json:"requestId"`
			Decision *struct {
				Kind   string `json:"kind"`
				Reason string `json:"reason"`
				SendAt *int64 `json:"sendAt"`
			} `json:"decision"`
		} `json:"diagnostic"`
	}
	out, err := a.runBounded(ctx, "provider-retry", "explain", id, "--json")
	if err != nil || len(out) > maxRetryPluginOutput || json.Unmarshal(out, &explain) != nil || explain.Thread != id {
		return
	}
	if d := explain.Diagnostic; d != nil && d.Decision != nil && d.Decision.Kind == "retry" {
		e.DecidedRequest, e.DecidedReason, e.DecidedAt = d.Request, d.Decision.Reason, millis(d.Decision.SendAt)
	}
}

func (a *Adapter) queuedStill(ctx context.Context, thread string, read decide.QueuedRow) (there, same bool, rows int, err error) {
	now, err := a.queueRows(ctx, thread)
	if err != nil {
		return false, false, 0, err
	}
	for _, r := range now {
		if r.ID == read.ID {
			return true, r.read() == read, len(now), nil
		}
	}
	return false, false, len(now), nil
}

func (a *Adapter) deleteQueued(ctx context.Context, thread, row string) (bool, error) {
	out, err := a.run(ctx, "", "thread", "queue", "delete", thread, row, "--json")
	if code, ok := envelopeError(out); ok {
		if code == "queued_message_not_found" || code == "not_found" {
			return false, nil
		}
		if code == "invalid_request" {
			if there, _, _, err := a.queuedStill(ctx, thread, decide.QueuedRow{ID: row}); err == nil && !there {
				return false, nil
			}
		}
		return false, &adapter.LaneStopError{Class: safeCode(code), Err: errors.New("bb thread queue delete: " + safeCode(code))}
	}
	if err != nil || ctx.Err() != nil {
		return false, laneError(out, err, ctx)
	}
	return true, nil
}

var _ adapter.ProviderRetryReleaser = (*Adapter)(nil)
