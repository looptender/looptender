package nativelane

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
)

// ErrCap is returned when a cap or the machine's load refuses a spawn. The
// caller exits 75 and the coordinator tries again later.
var ErrCap = errors.New("native lanes: at a cap")

// ErrDisabled is returned when a person has not enabled lanes for the loop.
var ErrDisabled = errors.New("native lanes: not enabled for this loop; a person runs `looptender lanes enable`")

// Request is one spawn.
type Request struct {
	StateDir   string
	Loop       string
	ID         string
	Route      string
	Agent      config.Agent // the route as the person configured it
	Repo       string
	Base       string
	Branch     string
	PromptFile string
}

// Deps are the side effects a spawn makes, replaced in tests.
type Deps struct {
	Now func() time.Time
	// Git runs git with args in dir.
	Git func(ctx context.Context, dir string, args ...string) error
	// Start starts the lane's first turn.
	Start func(ctx context.Context, agent config.Agent, turnDir, prompt string) error
}

// StartHeadless starts a turn with the existing headless runner.
func StartHeadless(ctx context.Context, agent config.Agent, turnDir, prompt string) error {
	h, ok := runner.New(agent, turnDir)
	if !ok {
		return errors.New("native lanes: the route has no headless runner")
	}
	return h.Send(ctx, prompt, adapter.ModeAuto)
}

// LaneAgent is the route's agent with the lane's working directory and
// environment. Nothing else of the person's route is changed.
func LaneAgent(a config.Agent, worktree, handoff, id string) (config.Agent, error) {
	if a.Adapter != "claude" || a.Claude == nil {
		return config.Agent{}, fmt.Errorf("native lanes: route adapter %q is not supported yet; this build runs headless Claude Code lanes only", a.Adapter)
	}
	c := *a.Claude
	c.Workdir = worktree
	env := make(map[string]string, len(c.Env)+2)
	for k, v := range c.Env {
		env[k] = v
	}
	env[EnvHandoff], env[EnvLaneID] = handoff, id
	c.Env = env
	c.ExtraArgs = append([]string(nil), c.ExtraArgs...)
	a.Claude = &c
	return a, nil
}

func readPrompt(path string) (string, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", errors.New("native lanes: the prompt file is not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxPrompt+1))
	if err != nil {
		return "", err
	}
	if len(b) > MaxPrompt || strings.TrimSpace(string(b)) == "" {
		return "", fmt.Errorf("native lanes: the prompt file must be non-empty and at most %d bytes", MaxPrompt)
	}
	return string(b), nil
}

// activeOrUnknown counts lanes that hold a running slot.
func activeOrUnknown(f File) int {
	n := 0
	for _, l := range f.Lanes {
		if l.State == Running || l.State == Unknown {
			n++
		}
	}
	return n
}

func spawnedSince(f File, since time.Time) int {
	n := 0
	for _, l := range f.Lanes {
		if l.SpawnedAt.After(since) {
			n++
		}
	}
	return n
}

// Spawn creates the lane's worktree, records it, then starts its first
// turn. The record is saved before the turn starts, as unknown, so a crash
// or a failed start leaves a lane that counts against the caps and is never
// started again. It never deletes a worktree, a branch or a lane.
func Spawn(ctx context.Context, r Request, d Deps) (Lane, error) {
	if !ValidID(r.ID) {
		return Lane{}, errors.New("native lanes: --id must be 1-40 lowercase letters, digits or dashes")
	}
	if r.Branch == "" || r.Base == "" || strings.HasPrefix(r.Branch, "-") || strings.HasPrefix(r.Base, "-") {
		return Lane{}, errors.New("native lanes: --branch and --base are required")
	}
	if !filepath.IsAbs(r.Repo) {
		return Lane{}, errors.New("native lanes: --repo must be an absolute path")
	}
	prompt, err := readPrompt(r.PromptFile)
	if err != nil {
		return Lane{}, err
	}
	laneDir := LaneDir(r.StateDir, r.ID)
	worktree := filepath.Join(laneDir, worktreeName)
	agent, err := LaneAgent(r.Agent, worktree, HandoffPath(r.StateDir, r.ID), r.ID)
	if err != nil {
		return Lane{}, err
	}
	now := d.Now().UTC()
	lane := Lane{ID: r.ID, Loop: r.Loop, Route: r.Route, Adapter: r.Agent.Adapter, Backend: BackendHeadless,
		Repo: r.Repo, Base: r.Base, Branch: r.Branch, Worktree: worktree, SpawnedAt: now, State: Unknown}
	err = update(r.StateDir, func(f *File) (bool, error) {
		switch {
		case !f.Enabled:
			return false, ErrDisabled
		case len(f.Lanes) >= MaxLanes:
			return false, fmt.Errorf("native lanes: the record holds %d lanes, its limit", MaxLanes)
		case activeOrUnknown(*f) >= f.MaxActive:
			return false, fmt.Errorf("%w: %d lane(s) running or unknown, max-active %d", ErrCap, activeOrUnknown(*f), f.MaxActive)
		case spawnedSince(*f, now.Add(-24*time.Hour)) >= f.MaxPerDay:
			return false, fmt.Errorf("%w: max-per-day %d reached", ErrCap, f.MaxPerDay)
		}
		if _, dup := f.Find(r.ID); dup {
			return false, fmt.Errorf("native lanes: lane %q already exists", r.ID)
		}
		if err := os.Mkdir(laneDir, 0o700); err != nil {
			return false, fmt.Errorf("native lanes: lane directory: %w", err)
		}
		if err := os.WriteFile(filepath.Join(laneDir, promptName), []byte(prompt), 0o600); err != nil {
			return false, err
		}
		if err := d.Git(ctx, r.Repo, "worktree", "add", "-b", r.Branch, "--", worktree, r.Base); err != nil {
			// Nothing was recorded. Only the brief copy and the empty lane
			// directory this call made are taken back; os.Remove leaves a
			// directory git wrote into.
			_ = os.Remove(filepath.Join(laneDir, promptName))
			_ = os.Remove(laneDir)
			return false, fmt.Errorf("native lanes: git worktree add: %w", err)
		}
		f.Lanes = append(f.Lanes, lane)
		return true, nil
	})
	if err != nil {
		return Lane{}, err
	}
	if err := d.Start(ctx, agent, TurnDir(r.StateDir, r.ID), prompt); err != nil {
		// Held as unknown: the turn may or may not have started.
		return lane, fmt.Errorf("native lanes: lane %q recorded but its turn was not confirmed started; it is held and will not be retried: %w", r.ID, err)
	}
	err = update(r.StateDir, func(f *File) (bool, error) {
		for i := range f.Lanes {
			if f.Lanes[i].ID == r.ID && f.Lanes[i].State == Unknown {
				f.Lanes[i].State = Running
				lane = f.Lanes[i]
				return true, nil
			}
		}
		return false, nil
	})
	return lane, err
}
