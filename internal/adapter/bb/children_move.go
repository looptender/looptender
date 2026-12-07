package bb

import (
	"context"
	"encoding/json"
	"errors"
)

const MaxListedChildren = maxListed

type ListedChild struct {
	ID       string
	Archived bool
	Status   string
}

type ChildRun func(ctx context.Context, args ...string) ([]byte, error)

type Children struct{ Run ChildRun }

func (a *Adapter) ListChildren(ctx context.Context, parent string) ([]ListedChild, error) {
	return a.children().ListChildren(ctx, parent)
}

func (a *Adapter) SetParent(ctx context.Context, child, parent string) error {
	return a.children().SetParent(ctx, child, parent)
}

func (a *Adapter) children() Children {
	return Children{Run: func(ctx context.Context, args ...string) ([]byte, error) { return a.run(ctx, "", args...) }}
}

func (c Children) ListChildren(ctx context.Context, parent string) ([]ListedChild, error) {
	if !childIDPattern.MatchString(parent) {
		return nil, errors.New("bb thread list: invalid parent")
	}
	out, err := c.Run(ctx, "thread", "list", "--parent-thread", parent, "--include-hidden", "--json")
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
		listed = append(listed, ListedChild{ID: c.ID, Archived: c.ArchivedAt != nil || c.DeletedAt != nil, Status: c.Status})
	}
	return listed, nil
}

func (c Children) SetParent(ctx context.Context, child, parent string) error {
	if !childIDPattern.MatchString(child) || !childIDPattern.MatchString(parent) || child == parent {
		return errors.New("bb thread update: invalid thread")
	}
	out, err := c.Run(ctx, "thread", "update", child, "--parent-thread", parent, "--json")
	if code, ok := envelopeError(out); ok {
		return errors.New("bb thread update: " + code)
	}
	if err != nil {
		return errors.New("bb thread update: failed")
	}
	return nil
}
