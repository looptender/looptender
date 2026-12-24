package bb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"regexp"
	"sort"

	"github.com/looptender/looptender/internal/winbatch"
)

var placeIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

var ErrSpawnUncertain = errors.New("bb thread spawn: outcome unknown")

var ErrSpawnRefused = errors.New("bb thread spawn: refused before creation")

var ErrSpawnNotStarted = fmt.Errorf("%w: the bb CLI could not be started", ErrSpawnUncertain)

func endedOnItsOwn(ctx context.Context, err error) bool {
	if err == nil {
		return true
	}
	if ctx.Err() != nil || errors.Is(err, errStopped) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || notStarted(err) {
		return false
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ProcessState != nil && !exit.Exited() {
		return false
	}
	return true
}

func notStarted(err error) bool {
	var start *exec.Error
	var path *fs.PathError
	return errors.As(err, &start) || errors.As(err, &path) || errors.Is(err, exec.ErrNotFound) || errors.Is(err, winbatch.ErrUnsafe)
}

var invocationMistakes = map[string]bool{
	"unknown_command": true, "unknown_option": true, "missing_required": true,
	"unexpected_argument": true, "invalid_value": true, "missing_command": true,
}

var PermissionModes = []string{"accept-edits", "auto", "full"}

const maxListed = 5000

type Place struct {
	Project     string
	Environment string
}

type SpawnRequest struct {
	Place
	Provider   string
	Model      string
	Reasoning  string
	Permission string
	Title      string
	Prompt     string
	Parent     string
}

func (a *Adapter) PlaceOf(ctx context.Context, thread string) (Place, error) {
	if !childIDPattern.MatchString(thread) {
		return Place{}, errors.New("bb thread show: invalid thread id")
	}
	out, err := a.showThread(ctx, thread)
	if code, ok := envelopeError(out); ok {
		return Place{}, errors.New("bb thread show: " + code)
	}
	if err != nil {
		return Place{}, errors.New("bb thread show: failed")
	}
	var resp struct {
		Thread *struct {
			ID          string `json:"id"`
			Project     string `json:"projectId"`
			Environment string `json:"environmentId"`
		} `json:"thread"`
	}
	if json.Unmarshal(out, &resp) != nil || resp.Thread == nil || resp.Thread.ID != thread ||
		!placeIDPattern.MatchString(resp.Thread.Project) || !placeIDPattern.MatchString(resp.Thread.Environment) {
		return Place{}, errors.New("bb thread show: unexpected JSON")
	}
	return Place{Project: resp.Thread.Project, Environment: resp.Thread.Environment}, nil
}

type ThreadInfo struct {
	Place
	Provider   string
	Permission string
}

func (a *Adapter) InfoOf(ctx context.Context, thread string) (ThreadInfo, error) {
	if !childIDPattern.MatchString(thread) {
		return ThreadInfo{}, errors.New("bb thread show: invalid thread id")
	}
	out, err := a.showThread(ctx, thread)
	if code, ok := envelopeError(out); ok {
		return ThreadInfo{}, errors.New("bb thread show: " + code)
	}
	if err != nil {
		return ThreadInfo{}, errors.New("bb thread show: failed")
	}
	var resp struct {
		Thread *struct {
			ID          string `json:"id"`
			Project     string `json:"projectId"`
			Environment string `json:"environmentId"`
			Provider    string `json:"providerId"`
			Permission  string `json:"permissionMode"`
		} `json:"thread"`
	}
	if json.Unmarshal(out, &resp) != nil || resp.Thread == nil || resp.Thread.ID != thread ||
		!placeIDPattern.MatchString(resp.Thread.Project) || !placeIDPattern.MatchString(resp.Thread.Environment) || !placeIDPattern.MatchString(resp.Thread.Provider) {
		return ThreadInfo{}, errors.New("bb thread show: unexpected JSON")
	}
	info := ThreadInfo{Place: Place{Project: resp.Thread.Project, Environment: resp.Thread.Environment}, Provider: resp.Thread.Provider}
	for _, m := range PermissionModes {
		if resp.Thread.Permission == m {
			info.Permission = m
		}
	}
	return info, nil
}

func (a *Adapter) FindByTitle(ctx context.Context, p Place, title string) ([]string, error) {
	if !placeIDPattern.MatchString(p.Project) || !placeIDPattern.MatchString(p.Environment) || title == "" {
		return nil, errors.New("bb thread list: invalid place or title")
	}
	out, err := a.run(ctx, "", "thread", "list", "--project", p.Project, "--environment", p.Environment, "--include-hidden", "--json")
	if code, ok := envelopeError(out); ok {
		return nil, errors.New("bb thread list: " + code)
	}
	if err != nil {
		return nil, errors.New("bb thread list: failed")
	}
	var threads []struct {
		ID    string  `json:"id"`
		Title *string `json:"title"`
	}
	if json.Unmarshal(out, &threads) != nil || threads == nil || len(threads) > maxListed {
		return nil, errors.New("bb thread list: unexpected JSON")
	}
	ids := []string{}
	for _, t := range threads {
		if t.Title == nil || *t.Title != title {
			continue
		}
		if !childIDPattern.MatchString(t.ID) {
			return nil, errors.New("bb thread list: unexpected thread id")
		}
		ids = append(ids, t.ID)
	}
	sort.Strings(ids)
	return ids, nil
}

func (a *Adapter) Spawn(ctx context.Context, r SpawnRequest) (string, error) {
	permitted := false
	for _, m := range PermissionModes {
		permitted = permitted || r.Permission == m
	}
	if !placeIDPattern.MatchString(r.Project) || !placeIDPattern.MatchString(r.Environment) || r.Provider == "" || r.Title == "" || r.Prompt == "" || !permitted {
		return "", ErrSpawnRefused
	}
	args := []string{"thread", "spawn", "--project", r.Project, "--environment", r.Environment, "--provider", r.Provider, "--permission-mode", r.Permission, "--title", r.Title, "--prompt-file", "-", "--json"}
	if r.Model != "" {
		args = append(args, "--model", r.Model)
	}
	if r.Reasoning != "" {
		args = append(args, "--reasoning-level", r.Reasoning)
	}
	if r.Parent != "" {
		if !childIDPattern.MatchString(r.Parent) {
			return "", ErrSpawnRefused
		}
		args = append(args, "--parent-thread", r.Parent)
	}
	out, err := a.run(ctx, r.Prompt, args...)
	if code, ok := envelopeError(out); ok {
		if invocationMistakes[code] && endedOnItsOwn(ctx, err) {
			return "", ErrSpawnRefused
		}
		return "", ErrSpawnUncertain
	}
	if err != nil && notStarted(err) {
		return "", ErrSpawnNotStarted
	}
	var created struct {
		ID          string `json:"id"`
		Project     string `json:"projectId"`
		Environment string `json:"environmentId"`
	}
	if err != nil || json.Unmarshal(out, &created) != nil || !childIDPattern.MatchString(created.ID) {
		return "", ErrSpawnUncertain
	}
	return created.ID, nil
}
