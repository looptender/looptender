package bb

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

func (a *Adapter) LaneRoot() string { return a.cfg.Thread }

const (
	laneListPage = 200
	laneListMax  = 5000
	laneListLong = 5 * time.Second
)

type listedLane struct {
	ID         string  `json:"id"`
	Status     string  `json:"status"`
	QueuedWork *string `json:"queuedWork"`
}

func (l listedLane) stopOrder() int {
	resting := l.Status == "idle" || l.Status == "stopping" || l.Status == "error" && l.QueuedWork != nil
	switch {
	case l.Status == "error" && l.QueuedWork != nil && *l.QueuedWork != "none":
		return 0
	case l.Status == "pending" || resting && l.QueuedWork != nil && *l.QueuedWork != "none":
		return 1
	case resting:
		return 2
	}
	return 0
}

func (a *Adapter) listLanes(ctx context.Context, parent string, extra ...string) ([]listedLane, error) {
	args := append([]string{"thread", "list", "--parent-thread", parent, "--include-hidden"}, extra...)
	out, err := a.run(ctx, "", append(args, "--json")...)
	if err != nil || ctx.Err() != nil {
		return nil, laneError(out, err, ctx)
	}
	var listed []listedLane
	if json.Unmarshal(out, &listed) != nil || listed == nil || len(listed) > laneListMax {
		return nil, &adapter.LaneStopError{Class: "listing_unreadable", Err: errors.New("bb thread list: not a bounded array")}
	}
	return listed, nil
}

func (a *Adapter) listAllLanes(ctx context.Context, parent string) ([]listedLane, error) {
	limit := laneListLong
	if by, ok := ctx.Deadline(); ok {
		limit = min(limit, time.Until(by)/2)
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	return a.listLanes(ctx, parent, "--limit", strconv.Itoa(laneListMax))
}

func (a *Adapter) LaneChildren(ctx context.Context, parent string, max int) ([]adapter.LaneInfo, int, error) {
	if !childIDPattern.MatchString(parent) {
		return nil, 0, errors.New("bb: not a thread ID")
	}
	listed, err := a.listLanes(ctx, parent)
	if err != nil {
		return nil, 0, err
	}
	var partial error
	if len(listed) == laneListPage {
		all, err := a.listAllLanes(ctx, parent)
		switch {
		case err != nil:
			partial = err
		case len(all) == laneListMax:
			listed, partial = all, &adapter.LaneStopError{Class: "listing_unreadable", Err: errors.New("bb thread list: more lanes than one listing holds")}
		default:
			listed = all
		}
	}
	slices.SortStableFunc(listed, func(x, y listedLane) int { return x.stopOrder() - y.stopOrder() })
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
	return kids, notChecked, partial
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

func (a *Adapter) CancelLaneRetry(ctx context.Context, id string) (decide.RetryOwner, error) {
	if !childIDPattern.MatchString(id) || id == a.cfg.Thread {
		return decide.RetryUnproven, &adapter.LaneStopError{Class: "not_a_lane", Err: errors.New("bb: refused a thread that is not a lane")}
	}
	owner, row, queued, err := a.ownRetry(ctx, id)
	if err == nil && queued == 0 {
		return decide.RetryGone, nil
	}
	if err != nil || owner != decide.RetryOwn {
		return owner, err
	}
	there, same, _, err := a.queuedStill(ctx, id, row)
	switch {
	case err != nil:
		return decide.RetryUnproven, err
	case !there:
		return decide.RetryGone, nil
	case !same:
		return decide.RetryUnproven, nil
	}
	deleted, err := a.deleteQueued(ctx, id, row.ID)
	switch {
	case err != nil:
		return decide.RetryUnproven, err
	case !deleted:
		return decide.RetryGone, nil
	}
	return decide.RetryOwn, nil
}

func (a *Adapter) LaneOptions(ctx context.Context, id string) decide.ThreadOptions {
	info, _ := a.showLane(ctx, id, a.cfg.Thread)
	return decide.ThreadOptions{Read: info.Verified, State: adapter.ParseState(info.Status), Queued: info.Queued}
}

const laneQueueMax = 50

var queuedIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func (a *Adapter) DeleteLaneQueue(ctx context.Context, id string) (int, error) {
	if !childIDPattern.MatchString(id) || id == a.cfg.Thread {
		return 0, &adapter.LaneStopError{Class: "not_a_lane", Err: errors.New("bb: refused a thread that is not a lane")}
	}
	rows, err := a.queueRows(ctx, id)
	if err != nil {
		return 0, err
	}
	deleted := 0
	for _, r := range rows {
		ok, err := a.deleteQueued(ctx, id, r.ID)
		if err != nil {
			return deleted, err
		}
		if ok {
			deleted++
		}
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

var _ adapter.LaneStopper = (*Adapter)(nil)
