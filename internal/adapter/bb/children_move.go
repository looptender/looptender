package bb

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

const MaxListedChildren = maxListed

type ListedChild struct {
	ID       string
	Archived bool
	Status   string
	Queued   bool
	Busy     bool
	ActiveAt time.Time
	Notices  string
}

type ChildRun func(ctx context.Context, args ...string) ([]byte, error)

type Children struct{ Run ChildRun }

func (a *Adapter) ListChildren(ctx context.Context, parent string) ([]ListedChild, error) {
	return a.children().ListChildren(ctx, parent)
}

func (a *Adapter) SetParent(ctx context.Context, child, parent string) error {
	return a.children().SetParent(ctx, child, parent)
}

func (a *Adapter) SetParentQuietly(ctx context.Context, child, parent string) error {
	return a.children().SetParentQuietly(ctx, child, parent)
}

func (a *Adapter) SetNotices(ctx context.Context, child, value string) error {
	return a.children().SetNotices(ctx, child, value)
}

func (a *Adapter) ReadChild(ctx context.Context, child string) (ListedChild, bool, error) {
	return a.children().ReadChild(ctx, child)
}

func (a *Adapter) children() Children {
	return Children{Run: func(ctx context.Context, args ...string) ([]byte, error) { return a.run(ctx, "", args...) }}
}

func (c Children) ListChildren(ctx context.Context, parent string) ([]ListedChild, error) {
	if !childIDPattern.MatchString(parent) {
		return nil, errors.New("bb thread list: invalid parent")
	}
	listed, err := c.listChildren(ctx, parent)
	if err != nil || len(listed) != childPageSize {
		return listed, err
	}
	if all, err := c.listChildren(ctx, parent, "--limit", strconv.Itoa(MaxListedChildren)); err == nil {
		return all, nil
	}
	return listed, ctx.Err()
}

func (c Children) listChildren(ctx context.Context, parent string, limit ...string) ([]ListedChild, error) {
	args := append([]string{"thread", "list", "--parent-thread", parent, "--include-hidden"}, limit...)
	out, err := c.Run(ctx, append(args, "--json")...)
	if code, ok := envelopeError(out); ok {
		return nil, errors.New("bb thread list: " + code)
	}
	if err != nil {
		return nil, errors.New("bb thread list: failed")
	}
	var children []struct {
		ID         string `json:"id"`
		Status     string `json:"status"`
		ArchivedAt *int64 `json:"archivedAt"`
		DeletedAt  *int64 `json:"deletedAt"`
		QueuedWork string `json:"queuedWork"`
		ChangedAt  int64  `json:"statusChangedAt"`
		UpdatedAt  int64  `json:"updatedAt"`
		Notices    string `json:"parentNotifications"`
		Activity   struct {
			Agents    int `json:"activeBackgroundAgentCount"`
			Commands  int `json:"activeBackgroundCommandCount"`
			Workflows int `json:"activeWorkflowCount"`
		} `json:"activity"`
	}
	if json.Unmarshal(out, &children) != nil || children == nil || len(children) > MaxListedChildren {
		return nil, errors.New("bb thread list: unexpected JSON")
	}
	listed := make([]ListedChild, 0, len(children))
	seen := map[string]bool{}
	for _, c := range children {
		if !childIDPattern.MatchString(c.ID) || c.ID == parent {
			return nil, errors.New("bb thread list: unexpected thread id")
		}
		if seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		child := ListedChild{ID: c.ID, Archived: c.ArchivedAt != nil || c.DeletedAt != nil, Status: c.Status, Notices: c.Notices,
			Queued: c.QueuedWork != "" && c.QueuedWork != "none",
			Busy:   c.Activity.Agents+c.Activity.Commands+c.Activity.Workflows > 0}
		if at := cmp.Or(c.ChangedAt, c.UpdatedAt); at > 0 {
			child.ActiveAt = time.UnixMilli(at).UTC()
		}
		listed = append(listed, child)
	}
	return listed, nil
}

func (c Children) SetParent(ctx context.Context, child, parent string) error {
	if !childIDPattern.MatchString(child) || !childIDPattern.MatchString(parent) || child == parent {
		return errors.New("bb thread update: invalid thread")
	}
	return c.update(ctx, child, "--parent-thread", parent)
}

func (c Children) SetParentQuietly(ctx context.Context, child, parent string) error {
	if !childIDPattern.MatchString(child) || !childIDPattern.MatchString(parent) || child == parent {
		return errors.New("bb thread update: invalid thread")
	}
	return c.update(ctx, child, "--parent-thread", parent, "--parent-notifications", "off")
}

func (c Children) SetNotices(ctx context.Context, child, value string) error {
	if !childIDPattern.MatchString(child) || value != "auto" {
		return errors.New("bb thread update: invalid thread or setting")
	}
	return c.update(ctx, child, "--parent-notifications", value)
}

func (c Children) update(ctx context.Context, child string, change ...string) error {
	out, err := c.Run(ctx, append(append([]string{"thread", "update", child}, change...), "--json")...)
	if code, ok := envelopeError(out); ok {
		return errors.New("bb thread update: " + code)
	}
	if err != nil {
		return errors.New("bb thread update: failed")
	}
	return nil
}

func (c Children) ReadChild(ctx context.Context, child string) (listed ListedChild, gone bool, err error) {
	if !childIDPattern.MatchString(child) {
		return ListedChild{}, false, errors.New("bb thread show: invalid thread")
	}
	out, runErr := c.Run(ctx, "thread", "show", child, "--json")
	body, gone := childShowBody(out)
	if gone {
		return ListedChild{}, true, nil
	}
	if runErr != nil || body == nil {
		return ListedChild{}, false, errors.New("bb thread show: failed")
	}
	var row struct {
		ID         string `json:"id"`
		Status     string `json:"status"`
		Notices    string `json:"parentNotifications"`
		ArchivedAt *int64 `json:"archivedAt"`
		DeletedAt  *int64 `json:"deletedAt"`
	}
	if json.Unmarshal(body, &row) != nil || row.ID != child {
		return ListedChild{}, false, errors.New("bb thread show: unexpected JSON")
	}
	return ListedChild{ID: child, Status: row.Status, Notices: row.Notices, Archived: row.ArchivedAt != nil || row.DeletedAt != nil}, false, nil
}
