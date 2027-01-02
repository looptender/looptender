package nativelane

import (
	"context"
	"errors"
	"fmt"
	"io"
	neturl "net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/codexreach"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/gitexec"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/winbatch"
)

var ErrCap = errors.New("native lanes: at a cap")

var ErrWindowSpent = errors.New("native lanes: the route's usage window is spent")

var ErrWindowUnknown = errors.New("native lanes: " + state.UsageLimitFileName + " could not be read, so whether the route is at a usage limit is unknown; a person moves " + snapshot.FileWords("the file", state.UsageLimitFileName) + " out of the loop's state directory, then the lane can be asked for again")

var ErrDisabled = errors.New("native lanes: not enabled for this loop; a person runs `looptender lanes enable`")

type Request struct {
	MoveRoutes   *config.Fallbacks
	MoveClock    func() time.Time
	SavedHold    func(*control.File) error
	ClaudeScope  *ClaudeScope
	StateDir     string
	Loop         string
	ID           string
	Route        string
	Agent        config.Agent
	LoopAgents   []config.Agent
	Repo         string
	Base         string
	Branch       string
	PromptFile   string
	PromptText   string
	SpentUntil   time.Time
	AllowedRepos []string
	OwnFolders   bool
	Agreement    prompt.WorkingAgreement
	Bounds       config.LaneBounds
}

var ErrMetered = errors.New("native lanes: a lane does not run on a metered route; its spend would not count against the loop's ceilings")

type Deps struct {
	Now       func() time.Time
	Git       func(ctx context.Context, dir string, args ...string) error
	GitOutput func(ctx context.Context, dir string, args ...string) (string, error)
	Start     func(ctx context.Context, agent config.Agent, turnDir, prompt string) error
	Getenv    func(string) string
	Nonce     func() (string, error)
	Origin    RemoteRead
}

func RunGit(ctx context.Context, dir string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-C", dir}, args...)...)
	winbatch.Quote(cmd)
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

func gitCommonDirArgs() []string {
	return []string{"rev-parse", "--path-format=absolute", "--git-common-dir"}
}

func RunGitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := gitexec.Progress(ctx, os.Environ(), append([]string{"-C", dir}, args...)...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 400 {
			msg = msg[:400]
		}
		return "", fmt.Errorf("%w: %s", err, msg)
	}
	if slices.Equal(args, gitCommonDirArgs()) {
		return strings.TrimSuffix(stdout.String(), "\n"), nil
	}
	return strings.TrimSpace(stdout.String()), nil
}

func StartHeadless(ctx context.Context, agent config.Agent, turnDir, prompt string) error {
	if agent.Adapter == "antigravity" {
		return startAntigravity(ctx, agent, turnDir, prompt)
	}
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
	f, err := snapshot.Open(path)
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
		for _, m := range l.Moves {
			if m.At.After(since) {
				n++
			}
		}
		if l.SpawnedAt.After(since) {
			n++
		}
	}
	return n
}

func Spawn(ctx context.Context, r Request, d Deps) (Lane, error) {
	return spawn(ctx, r, d, AntigravityLanesVerified)
}

func spawn(ctx context.Context, r Request, d Deps, verified bool) (Lane, error) {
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
	if err := checkBounds(r); err != nil {
		return Lane{}, err
	}
	prompt, err := resolvePrompt(r)
	if err != nil {
		return Lane{}, err
	}
	task := prompt
	prompt = withAgreement(prompt, r.Agreement)
	if r.Agent.Adapter == "antigravity" {
		prompt += handoffInstructions(r.ID, fmt.Sprintf("%q", HandoffPath(r.StateDir, r.ID)), "Check the fields above before you finish. Use file tools for the handoff so it needs no command.")
	} else {
		prompt += HandoffInstructions(r.ID)
	}
	laneDir := LaneDir(r.StateDir, r.ID)
	worktree := filepath.Join(laneDir, worktreeName)
	agent, err := LaneAgentWith(r.Agent, worktree, HandoffPath(r.StateDir, r.ID), r.ID, r.OwnFolders)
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
	login := loginOf(agent, getenv)
	if agent.Adapter != "antigravity" && r.MoveRoutes.AllowsNativeMoves() {
		lane.MoveLogin = login
		lane.ProviderRule = grantProviderSteps(r, lane, agent, task, getenv)
		if lane.MoveLogin != "" && (lane.ProviderRule != nil || r.MoveRoutes.MovesNativeLanes()) {
			lane.MoveSettings = settingsAtSpawn(agent, getenv)
		}
	}
	err = update(r.StateDir, func(f *File) (bool, error) {
		var profile []string
		if f.Enabled {
			if err := f.checkLaneRoute(r.StateDir, r.Agent, verified); err != nil {
				return false, err
			}
		}
		if f.LaneGit && f.Enabled {
			lane.MoveSettings = ""
			lane.ProviderRule = nil
			nonce, err := newNonce(d)
			if err != nil {
				return false, fmt.Errorf("native lanes: the lane's permission profile: %w", err)
			}
			lane.ProfileNonce, lane.ProfileNetwork = nonce, f.LaneNetwork
			if profile, err = LaneProfileArgs(r.StateDir, lane); err != nil {
				return false, err
			}
			if agent, err = WithLaneProfile(agent, profile); err != nil {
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
		if agent.Adapter == "antigravity" {
			if err := antigravityRoom(ctx, r, now); err != nil {
				return false, err
			}
		}
		if err := checkGitFolder(ctx, r, d, profile != nil); err != nil {
			return false, err
		}
		from, err := laneSource(ctx, r, d, profile != nil)
		if err != nil {
			return false, err
		}
		if err := os.Mkdir(laneDir, 0o700); err != nil {
			return false, fmt.Errorf("native lanes: lane directory: %w", err)
		}
		if err := os.Mkdir(OutDir(r.StateDir, r.ID), 0o700); err != nil {
			_ = os.Remove(laneDir)
			return false, fmt.Errorf("native lanes: handoff folder: %w", err)
		}
		if err := snapshot.WriteRegular(filepath.Join(laneDir, PromptName), []byte(prompt), 0o600); err != nil {
			return false, err
		}
		if lane.MoveLogin == "" && login != "" {
			if err := snapshot.WriteRegular(filepath.Join(laneDir, spawnLoginName), []byte(lane.loginEvidence(login)), 0o600); err != nil {
				return false, err
			}
		}
		if profile != nil {
			if err := createLaneRepository(ctx, d, r, from, laneDir, worktree); err != nil {
				_ = os.RemoveAll(filepath.Join(laneDir, LaneGitDirName))
				_ = os.RemoveAll(worktree)
				_ = os.Remove(filepath.Join(laneDir, PromptName))
				_ = os.Remove(filepath.Join(laneDir, spawnLoginName))
				_ = os.Remove(OutDir(r.StateDir, r.ID))
				_ = os.Remove(laneDir)
				return false, err
			}
		} else if err := d.Git(ctx, from.repo, append(from.args, "worktree", "add", "-b", r.Branch, "--", worktree, from.base)...); err != nil {
			_ = os.Remove(filepath.Join(laneDir, PromptName))
			_ = os.Remove(filepath.Join(laneDir, spawnLoginName))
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

func checkGitFolder(ctx context.Context, r Request, d Deps, laneGit bool) error {
	gitOut := d.GitOutput
	if gitOut == nil {
		gitOut = RunGitOutput
	}
	read := func(args ...string) (string, error) { return gitOut(ctx, r.Repo, args...) }
	reach := codexreach.Of(r.LoopAgents...)
	check := reach.Repository
	if laneGit {
		check = reach.PersonalSettings
	}
	if err := check(r.Repo, read); err != nil {
		return fmt.Errorf("native lanes: %w", err)
	}
	return nil
}

func newNonce(d Deps) (string, error) {
	if d.Nonce == nil {
		return NewProfileNonce()
	}
	n, err := d.Nonce()
	if err != nil {
		return "", err
	}
	if _, err := CodexLaneProfileName(n); err != nil {
		return "", err
	}
	return n, nil
}

func createLaneRepository(ctx context.Context, d Deps, r Request, from source, laneDir, worktree string) error {
	r.Repo, r.Base = from.repo, from.base
	gitOut := d.GitOutput
	if gitOut == nil {
		gitOut = RunGitOutput
	}
	origin := d.Origin
	if origin == nil {
		origin = ReadOriginURL
	}
	shallow, err := gitOut(ctx, r.Repo, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return fmt.Errorf("native lanes: reading the repository: %w", err)
	}
	if shallow != "false" {
		return errors.New("native lanes: lane Git needs a full clone; this repository is shallow")
	}
	partial, err := gitOut(ctx, r.Repo, "config", "--default", "", "--get", "extensions.partialclone")
	if err != nil {
		return fmt.Errorf("native lanes: reading the repository: %w", err)
	}
	if partial != "" {
		return errors.New("native lanes: lane Git needs a full clone; this repository is a partial clone")
	}
	if _, err := gitOut(ctx, r.Repo, "show-ref", "--verify", "--quiet", "refs/heads/"+r.Branch); err == nil {
		return fmt.Errorf("native lanes: branch %q already exists in the repository", r.Branch)
	} else if exit := (*exec.ExitError)(nil); !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return fmt.Errorf("native lanes: reading the repository: %w", err)
	}
	base, err := gitOut(ctx, r.Repo, "rev-parse", "--verify", "--quiet", "--end-of-options", r.Base+"^{commit}")
	if err != nil || !hexCommit.MatchString(base) {
		return fmt.Errorf("native lanes: --base %q is not a commit in the repository", r.Base)
	}
	common, err := gitOut(ctx, r.Repo, gitCommonDirArgs()...)
	if err != nil || !filepath.IsAbs(common) {
		return errors.New("native lanes: the repository's Git folder is unreadable")
	}
	raw, code, err := origin(ctx, filepath.Join(common, "config"))
	if err != nil && code != 1 {
		return errors.New("native lanes: the repository's origin is unreadable")
	}
	url := laneOriginURL(raw)
	gitDir := filepath.Join(laneDir, LaneGitDirName)
	if err := d.Git(ctx, laneDir, "clone", "--quiet", "--shared", "--no-checkout", "--template=", "--separate-git-dir", gitDir, "--", r.Repo, worktree); err != nil {
		return fmt.Errorf("native lanes: creating the lane's repository: %w", err)
	}
	if url != "" {
		err = d.Git(ctx, worktree, "remote", "set-url", "--", "origin", url)
	} else {
		err = d.Git(ctx, worktree, "remote", "remove", "origin")
	}
	if err != nil {
		return fmt.Errorf("native lanes: setting the lane's origin: %w", err)
	}
	if err := d.Git(ctx, worktree, append(from.args, "switch", "--quiet", "--no-guess", "-c", r.Branch, base)...); err != nil {
		return fmt.Errorf("native lanes: creating the lane's branch: %w", err)
	}
	return nil
}

func laneOriginURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	clean, _, reason := sanitizeRemote(raw)
	switch reason {
	case "":
	case ReasonLocalPathRemote:
		return clean
	default:
		return ""
	}
	if strings.Contains(raw, "://") {
		u, err := neturl.Parse(raw)
		if err == nil && u.User != nil && sshScheme(u.Scheme) {
			if _, hasPassword := u.User.Password(); !hasPassword && u.User.Username() != "" {
				u.User = neturl.User(u.User.Username())
				u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = "", false, "", ""
				return u.String()
			}
		}
		return clean
	}
	host := raw
	if i := strings.IndexByte(host, '/'); i >= 0 {
		host = host[:i]
	}
	if at := strings.LastIndexByte(host, '@'); at > 0 && !strings.ContainsAny(host[:at], ":@") {
		return host[:at+1] + clean
	}
	return clean
}

func sshScheme(scheme string) bool {
	switch strings.ToLower(scheme) {
	case "ssh", "git+ssh", "ssh+git":
		return true
	}
	return false
}
