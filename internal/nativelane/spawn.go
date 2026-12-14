package nativelane

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
)

var ErrCap = errors.New("native lanes: at a cap")

var ErrWindowSpent = errors.New("native lanes: the route's usage window is spent")

var ErrDisabled = errors.New("native lanes: not enabled for this loop; a person runs `looptender lanes enable`")

type Request struct {
	StateDir     string
	Loop         string
	ID           string
	Route        string
	Agent        config.Agent
	Repo         string
	Base         string
	Branch       string
	PromptFile   string
	PromptText   string
	SpentUntil   time.Time
	AllowedRepos []string
}

var ErrMetered = errors.New("native lanes: a lane does not run on a metered route; its spend would not count against the loop's ceilings")

type Deps struct {
	Now    func() time.Time
	Git    func(ctx context.Context, dir string, args ...string) error
	Start  func(ctx context.Context, agent config.Agent, turnDir, prompt string) error
	Getenv func(string) string
}

func RunGit(ctx context.Context, dir string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 400 {
			msg = msg[:400]
		}
		return fmt.Errorf("%w: %s", err, msg)
	}
	return nil
}

func StartHeadless(ctx context.Context, agent config.Agent, turnDir, prompt string) error {
	h, ok := runner.New(agent, turnDir)
	if !ok {
		return errors.New("native lanes: the route has no headless runner")
	}
	return h.Send(ctx, prompt, adapter.ModeAuto)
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

func resolvePrompt(r Request) (string, error) {
	if r.PromptFile != "" && r.PromptText != "" {
		return "", errors.New("native lanes: specify either a prompt file or prompt text, not both")
	}
	if r.PromptFile != "" {
		return readPrompt(r.PromptFile)
	}
	if len(r.PromptText) > MaxPrompt || strings.TrimSpace(r.PromptText) == "" {
		return "", fmt.Errorf("native lanes: the prompt must be non-empty and at most %d bytes", MaxPrompt)
	}
	return r.PromptText, nil
}

func ActiveOrUnknown(f File) int {
	n := 0
	for _, l := range f.Lanes {
		if l.State == Running || l.State == Unknown {
			n++
		}
	}
	return n
}

func SpawnedSince(f File, since time.Time) int {
	n := 0
	for _, l := range f.Lanes {
		if l.SpawnedAt.After(since) {
			n++
		}
	}
	return n
}

func Spawn(ctx context.Context, r Request, d Deps) (Lane, error) {
	if !ValidID(r.ID) || ReservedID(r.ID) {
		return Lane{}, errors.New("native lanes: --id must be 1-40 lowercase letters, digits or dashes, and not requests or refused")
	}
	if r.Branch == "" || r.Base == "" || strings.HasPrefix(r.Branch, "-") || strings.HasPrefix(r.Base, "-") {
		return Lane{}, errors.New("native lanes: --branch and --base are required")
	}
	if !PublishableBranch(r.Branch) {
		return Lane{}, errors.New("native lanes: --branch must be ASCII letters, digits, '-', '_', '.' and '/', at most 100 characters; it is published in the lane's record")
	}
	if !filepath.IsAbs(r.Repo) {
		return Lane{}, errors.New("native lanes: --repo must be an absolute path")
	}
	if r.Agent.BillingBasis() == billing.Metered {
		return Lane{}, ErrMetered
	}
	prompt, err := resolvePrompt(r)
	if err != nil {
		return Lane{}, err
	}
	prompt += HandoffInstructions(r.ID)
	laneDir := LaneDir(r.StateDir, r.ID)
	worktree := filepath.Join(laneDir, worktreeName)
	agent, err := LaneAgent(r.Agent, worktree, HandoffPath(r.StateDir, r.ID), r.ID)
	if err != nil {
		return Lane{}, err
	}
	if r.SpentUntil.After(d.Now()) {
		return Lane{}, fmt.Errorf("%w: route %s is at a usage limit until %s", ErrWindowSpent, r.Route, r.SpentUntil.UTC().Format(time.RFC3339))
	}
	now := d.Now().UTC()
	lane := Lane{ID: r.ID, Loop: r.Loop, Route: r.Route, Adapter: r.Agent.Adapter, Backend: BackendHeadless,
		Repo: r.Repo, Base: r.Base, Branch: r.Branch, Worktree: worktree, SpawnedAt: now, State: Unknown}
	getenv := d.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	lane.SessionHome = SessionHomeOf(r.Agent, getenv)
	err = update(r.StateDir, func(f *File) (bool, error) {
		if f.Enabled {
			if err := CheckRoute(r.Agent, f.Provider()); err != nil {
				return false, err
			}
		}
		switch {
		case !f.Enabled:
			return false, ErrDisabled
		case len(f.Lanes) >= MaxLanes:
			return false, fmt.Errorf("native lanes: the record holds %d lanes, its limit", MaxLanes)
		case ActiveOrUnknown(*f) >= f.MaxActive:
			return false, fmt.Errorf("%w: %d lane(s) running or unknown, max-active %d", ErrCap, ActiveOrUnknown(*f), f.MaxActive)
		case SpawnedSince(*f, now.Add(-24*time.Hour)) >= f.MaxPerDay:
			return false, fmt.Errorf("%w: max-per-day %d reached", ErrCap, f.MaxPerDay)
		}
		if _, dup := f.Find(r.ID); dup {
			return false, fmt.Errorf("native lanes: lane %q already exists", r.ID)
		}
		if err := os.Mkdir(laneDir, 0o700); err != nil {
			return false, fmt.Errorf("native lanes: lane directory: %w", err)
		}
		if err := os.Mkdir(OutDir(r.StateDir, r.ID), 0o700); err != nil {
			_ = os.Remove(laneDir)
			return false, fmt.Errorf("native lanes: handoff folder: %w", err)
		}
		if err := os.WriteFile(filepath.Join(laneDir, PromptName), []byte(prompt), 0o600); err != nil {
			return false, err
		}
		if err := d.Git(ctx, r.Repo, "worktree", "add", "-b", r.Branch, "--", worktree, r.Base); err != nil {
			_ = os.Remove(filepath.Join(laneDir, PromptName))
			_ = os.Remove(OutDir(r.StateDir, r.ID))
			_ = os.Remove(laneDir)
			return false, fmt.Errorf("native lanes: git worktree add: %w", err)
		}
		f.Lanes = append(f.Lanes, lane)
		return true, nil
	})
	if err != nil {
		return Lane{}, err
	}
	_ = RecordSpawnFacts(ctx, r.StateDir, lane)
	if err := d.Start(ctx, agent, TurnDir(r.StateDir, r.ID), prompt); err != nil {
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
