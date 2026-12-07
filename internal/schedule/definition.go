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

// Definition limits.
const (
	MaxNameLength  = 80
	MaxPromptBytes = 256 << 10
	DefaultTimeout = 30 * time.Minute
	MaxTimeout     = 4 * time.Hour
	minTimeout     = time.Minute
	maxPathLength  = 4096
)

// Providers an owned schedule can run.
var supportedProviders = map[string]bool{"claude-code": true, "codex": true}

// Route is the part of a standard route a schedule runs.
type Route struct {
	ID         string `json:"id"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	Effort     string `json:"effort,omitempty"`
	AccountDir string `json:"account_dir,omitempty"`
}

// RouteLookup finds a route in the standard route list.
type RouteLookup func(id string) (Route, error)

// StandardRoutes looks routes up in the person's standard route list.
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

// ReadPrompt reads a prompt file and returns its bytes and SHA-256.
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

// ParseTimeout reads a timeout, "" meaning the default.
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

// Draft is what a person gives to add a schedule.
type Draft struct {
	Name, Route, PromptFile, Workdir, Missed, Timeout string
	Trigger                                           Trigger
}

// New validates a draft and returns a disabled schedule.
func New(d Draft, now time.Time, routes RouteLookup) (Schedule, error) {
	s := Schedule{
		Name: d.Name, Route: d.Route, PromptFile: d.PromptFile, Workdir: d.Workdir,
		Trigger: d.Trigger, Missed: d.Missed, Timeout: d.Timeout, CreatedAt: now.UTC(),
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
	rev, err := s.CurrentRevision(routes)
	if err != nil {
		return Schedule{}, err
	}
	id, err := NewID()
	if err != nil {
		return Schedule{}, err
	}
	s.ID, s.Revision = id, rev
	return s, nil
}

// CurrentRevision reads the prompt file and the route as they are now and
// returns the revision they make with the rest of the definition. A change
// to any of them gives another revision.
func (s *Schedule) CurrentRevision(routes RouteLookup) (string, error) {
	if err := checkWorkdir(s.Workdir); err != nil {
		return "", err
	}
	_, digest, err := ReadPrompt(s.PromptFile)
	if err != nil {
		return "", err
	}
	r, err := routes(s.Route)
	if err != nil {
		return "", err
	}
	if err := checkRoute(r); err != nil {
		return "", err
	}
	s.PromptSHA256 = digest
	return revisionOf(*s, r), nil
}

func revisionOf(s Schedule, r Route) string {
	raw, _ := json.Marshal(struct {
		Name, PromptFile, PromptSHA256, Workdir, Missed, Timeout string
		Trigger                                                  Trigger
		Route                                                    Route
	}{s.Name, s.PromptFile, s.PromptSHA256, s.Workdir, s.Missed, s.Timeout, s.Trigger, r})
	sum := sha256.Sum256(raw)
	return "r" + hex.EncodeToString(sum[:8])
}
