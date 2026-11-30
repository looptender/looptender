package main

import (
	"fmt"
	"strings"

	"github.com/looptender/looptender/internal/config"
)

// The Git repositories a new loop tracks for progress (progress.repositories).
// By default the project; for a loop that continues another (--succeeds),
// the repositories that loop tracked, so continuing in another checkout or
// BB project keeps watching the work where it is; --repository, repeated,
// chooses them instead. Each must be an existing directory; the caller
// checks each for Git metadata.

// initRepository is one of them as the setup report shows it. InProject is
// whether it lies inside the new loop's project directory: a repository
// outside it is still tracked, and a person reviewing the setup sees which.
type initRepository struct {
	Path      string `json:"path"`
	InProject bool   `json:"inProject"`
	// From is "flag" (--repository), "predecessor" (the loop it continues)
	// or "project".
	From string `json:"from"`
}

// chooseInitRepositories is the decision. predecessor is the continued
// loop's progress.repositories, nil when there is none or it could not be
// loaded (then the project is used, as before this rule).
func chooseInitRepositories(project string, given, predecessor []string, resolve func(string) (string, error)) ([]initRepository, error) {
	from, paths := "project", []string{project}
	switch {
	case len(given) > 0:
		from, paths = "flag", given
	case len(predecessor) > 0:
		from, paths = "predecessor", predecessor
	}
	var out []initRepository
	seen := map[string]bool{}
	for _, p := range paths {
		dir, err := resolve(p)
		if err != nil {
			if from == "predecessor" {
				return nil, fmt.Errorf("repository %s, tracked by the loop this one continues, is not an existing directory here (%w); choose the repositories with --repository", p, err)
			}
			return nil, fmt.Errorf("repository %s: %w", p, err)
		}
		if seen[dir] {
			continue
		}
		seen[dir] = true
		out = append(out, initRepository{Path: dir, InProject: pathWithin(project, dir), From: from})
	}
	return out, nil
}

// predecessorRepositories is the continued loop's progress.repositories.
// When its configuration cannot be loaded, it returns why, so the plan says
// that only the project is tracked instead of dropping the inheritance
// silently (the succession itself then warns after creation, as it always has).
func predecessorRepositories(succeeds string) ([]string, string) {
	if succeeds == "" {
		return nil, ""
	}
	pred, err := config.Load(succeeds)
	if err != nil {
		return nil, "the configuration of the loop this one continues could not be loaded, so its repositories are not carried and only the project is tracked; choose them with --repository"
	}
	return pred.Loop.Progress.Repositories, ""
}

// repositoryFlags is --repository, repeated.
type repositoryFlags []string

func (r *repositoryFlags) String() string { return strings.Join(*r, ",") }
func (r *repositoryFlags) Set(v string) error {
	if strings.TrimSpace(v) != "" {
		*r = append(*r, v)
	}
	return nil
}

func repositoryPaths(rs []initRepository) []string {
	out := make([]string, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.Path)
	}
	return out
}
