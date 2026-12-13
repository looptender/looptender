package schedule

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/textfile"
)

const (
	MaxNameLength  = 80
	MaxPromptBytes = 256 << 10
	DefaultTimeout = 30 * time.Minute
	MaxTimeout     = 4 * time.Hour
	minTimeout     = time.Minute
	maxPathLength  = 4096
)

var supportedProviders = map[string]bool{"claude-code": true, "codex": true}

type Route struct {
	ID         string `json:"id"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	Effort     string `json:"effort,omitempty"`
	AccountDir string `json:"account_dir,omitempty"`
}

type RouteLookup func(id string) (Route, error)

func StandardRoutes(id string) (Route, error) {
	path, err := config.StandardRoutesPath()
	if err != nil {
		return Route{}, err
	}
	list, err := config.LoadRoutes(path)
	if err != nil {
		return Route{}, fmt.Errorf("standard route list: %w", err)
	}
	r, ok := list.Find(id)
	if !ok {
		return Route{}, fmt.Errorf("route %q is not in the standard route list", id)
	}
	return Route{ID: r.ID, Provider: r.Provider, Model: r.Model, Effort: r.Effort, AccountDir: r.AccountDir}, nil
}

func checkRoute(r Route) error {
	if !supportedProviders[r.Provider] {
		return fmt.Errorf("route %q uses provider %q; owned schedules run claude-code or codex", r.ID, r.Provider)
	}
	return nil
}

func ReadPrompt(path string) ([]byte, string, error) {
	if !filepath.IsAbs(path) || len(path) > maxPathLength {
		return nil, "", errors.New("the prompt file must be an absolute path")
	}
	raw, err := textfile.ReadRegular(path, MaxPromptBytes)
	if errors.Is(err, textfile.ErrTooLarge) {
		return nil, "", fmt.Errorf("the prompt file is larger than %d KiB", MaxPromptBytes>>10)
	}
	if err != nil {
		return nil, "", errors.New("the prompt file cannot be read as a regular file")
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, "", errors.New("the prompt file is empty")
	}
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:]), nil
}

func checkWorkdir(dir string) error {
	if !filepath.IsAbs(dir) || len(dir) > maxPathLength {
		return errors.New("the working directory must be an absolute path")
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return errors.New("the working directory is not an existing directory")
	}
	return nil
}

func checkName(name string) error {
	if strings.TrimSpace(name) == "" || len([]rune(name)) > MaxNameLength {
		return fmt.Errorf("the name must be 1-%d characters", MaxNameLength)
	}
	for _, r := range name {
		if !unicode.IsPrint(r) {
			return errors.New("the name must be printable characters")
		}
	}
	return nil
}

func ParseTimeout(s string) (time.Duration, error) {
	if s == "" {
		return DefaultTimeout, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < minTimeout || d > MaxTimeout {
		return 0, fmt.Errorf("timeout must be a duration from %s to %s", minTimeout, MaxTimeout)
	}
	return d, nil
}

type Draft struct {
	Name, Route, PromptFile, Workdir, Missed, Timeout string
	Command, Slug                                     string
	MaxCostUSD                                        float64
	Trigger                                           Trigger
}

func New(d Draft, now time.Time, routes RouteLookup) (Schedule, error) {
	s := Schedule{
		Name: d.Name, Route: d.Route, PromptFile: d.PromptFile, Workdir: d.Workdir,
		Trigger: d.Trigger, Missed: d.Missed, Timeout: d.Timeout, CreatedAt: now.UTC(),
	}
	if d.Command != "" {
		s.JobKind, s.Command, s.Slug, s.MaxCostUSD = JobCommand, d.Command, d.Slug, d.MaxCostUSD
		if s.MaxCostUSD == 0 {
			s.MaxCostUSD = CommandDefaultMaxCost
		}
	}
	if s.Missed == "" {
		s.Missed = MissedCoalesce
	}
	if s.Timeout == "" {
		s.Timeout = DefaultTimeout.String()
	}
	if s.Trigger.Kind == KindEvery && s.Trigger.Anchor.IsZero() {
		s.Trigger.Anchor = now.UTC().Truncate(time.Minute)
	}
	if err := checkName(s.Name); err != nil {
		return Schedule{}, err
	}
	if s.Missed != MissedCoalesce && s.Missed != MissedSkip {
		return Schedule{}, errors.New("missed must be coalesce or skip")
	}
	if _, err := ParseTimeout(s.Timeout); err != nil {
		return Schedule{}, err
	}
	if err := s.Trigger.Validate(now); err != nil {
		return Schedule{}, err
	}
	res, err := s.Resolve(routes)
	if err != nil {
		return Schedule{}, err
	}
	id, err := NewID()
	if err != nil {
		return Schedule{}, err
	}
	s.ID, s.Revision, s.PromptSHA256 = id, res.Revision, res.PromptSHA256
	return s, nil
}

type Resolved struct {
	Revision     string   `json:"revision"`
	PromptSHA256 string   `json:"prompt_sha256,omitempty"`
	PromptBytes  int      `json:"prompt_bytes,omitempty"`
	Prompt       []byte   `json:"-"`
	Route        Route    `json:"route"`
	Command      []string `json:"command,omitempty"`
	Project      *Project `json:"project,omitempty"`
}

func (s Schedule) Resolve(routes RouteLookup) (Resolved, error) {
	switch s.JobKind {
	case JobCommand:
		return s.resolveCommand()
	case "", JobAgent:
		if s.Command != "" || s.Slug != "" || s.MaxCostUSD != 0 {
			return Resolved{}, errors.New("an agent schedule takes no command, slug or cost cap")
		}
	default:
		return Resolved{}, fmt.Errorf("job kind %q is not one this build runs", s.JobKind)
	}
	if err := checkWorkdir(s.Workdir); err != nil {
		return Resolved{}, err
	}
	prompt, digest, err := ReadPrompt(s.PromptFile)
	if err != nil {
		return Resolved{}, err
	}
	r, err := routes(s.Route)
	if err != nil {
		return Resolved{}, err
	}
	if err := checkRoute(r); err != nil {
		return Resolved{}, err
	}
	return Resolved{Revision: revisionOf(s, digest, r), PromptSHA256: digest, PromptBytes: len(prompt), Prompt: prompt, Route: r}, nil
}

func (s Schedule) CurrentRevision(routes RouteLookup) (string, error) {
	res, err := s.Resolve(routes)
	return res.Revision, err
}

func revisionOf(s Schedule, digest string, r Route) string {
	raw, _ := json.Marshal(struct {
		Name, PromptFile, PromptSHA256, Workdir, Missed, Timeout string
		Trigger                                                  Trigger
		Route                                                    Route
	}{s.Name, s.PromptFile, digest, s.Workdir, s.Missed, s.Timeout, s.Trigger, r})
	sum := sha256.Sum256(raw)
	return "r" + hex.EncodeToString(sum[:8])
}
