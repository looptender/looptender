package main

import (
	"fmt"
	"strings"

	"github.com/looptender/looptender/internal/config"
)

type initRepository struct {
	Path      string `json:"path"`
	InProject bool   `json:"inProject"`
	From      string `json:"from"`
}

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

func predecessorLaneProgress(succeeds string) (bool, int, bool) {
	if succeeds == "" {
		return false, 0, false
	}
	pred, err := config.Load(succeeds)
	if err != nil {
		return false, 0, false
	}
	return pred.Loop.Progress.Lanes, pred.Loop.Progress.LaneExtensions, true
}

func predecessorLaneSlots(succeeds string) int {
	if succeeds == "" {
		return 0
	}
	pred, err := config.Load(succeeds)
	if err != nil {
		return 0
	}
	return pred.Loop.Progress.LaneSlots
}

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
