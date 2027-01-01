package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/codexreach"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	agentReachGit          = "git_folder"
	agentReachState        = "state_folder"
	agentReachUnread       = "git_unread"
	agentReachTimeout      = 5 * time.Second
	agentReachStateFix     = "Name a smaller codex.workdir or codex.writable_roots that does not contain it"
	agentReachLoopStateFix = "Put loop.state_dir outside the folders the agent can write, or name a smaller codex.workdir or codex.writable_roots"
)

type agentReachProblem struct {
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Folder string `json:"folder,omitempty"`
	Text   string `json:"text"`
	Fix    string `json:"fix"`
}

func gitReader(ctx context.Context, dir string) codexreach.Reader {
	return func(args ...string) (string, error) { return nativelane.RunGitOutput(ctx, dir, args...) }
}

func agentReachProblems(ctx context.Context, cfg *config.Config) []agentReachProblem {
	if cfg == nil {
		return nil
	}
	reach := codexreach.Of(nativelane.LoopAgents(cfg)...)
	if reach.Empty() {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, agentReachTimeout)
	defer cancel()
	out := agentStateProblems(reach, cfg.Loop.StateDir)
	for _, repo := range nativelane.LoopRepos(cfg) {
		err := reach.Repository(repo, gitReader(ctx, repo))
		var e *codexreach.Exposure
		if errors.As(err, &e) {
			out = append(out, agentReachProblem{Kind: agentReachGit, Path: e.Path, Folder: e.Root,
				Text: e.Found() + ", so Looptender creates no worktree from it and removes none of its worktrees", Fix: e.Fix()})
		} else if err != nil {
			out = append(out, agentReachProblem{Kind: agentReachUnread, Path: repo, Text: repo + ": " + err.Error(), Fix: "Check that `git -C <repository> status` works"})
		}
	}
	return out
}

func agentStateProblems(reach codexreach.Set, stateDir string) []agentReachProblem {
	var out []agentReachProblem
	shared, _ := userdir.State()
	for _, dir := range []struct{ path, name, fix string }{{shared, "Looptender's state directory", agentReachStateFix}, {stateDir, "this loop's state directory", agentReachLoopStateFix}} {
		root, ok := reach.Holding(dir.path)
		if !ok {
			continue
		}
		out = append(out, agentReachProblem{Kind: agentReachState, Path: dir.path, Folder: root,
			Text: fmt.Sprintf("the loop's Codex agent can write %s, %q: it is inside %q, a folder its sandbox can write, so the agent can change stops, holds, records and what a progress check reads%s", dir.name, dir.path, root, reach.Assumption()),
			Fix:  dir.fix})
		if shared != "" && pathWithin(filepath.Clean(shared), filepath.Clean(stateDir)) {
			break
		}
	}
	return out
}

func refuseAgentWritingState(cfg *config.Config) error {
	reach := codexreach.Of(nativelane.LoopAgents(cfg)...)
	if reach.Unset {
		return nil
	}
	if shared, err := userdir.State(); err == nil {
		if root, ok := reach.Holding(shared); ok {
			return fmt.Errorf("the Codex agent could write Looptender's state directory, %q: it is inside %q, a folder its sandbox can write, so the agent could change its own stops, holds and records. %s", shared, root, agentReachStateFix)
		}
	}
	if root, ok := reach.Holding(cfg.Loop.StateDir); ok {
		return fmt.Errorf("the Codex agent could write this loop's state directory, %q: it is inside %q, a folder its sandbox can write, so the agent could change the loop's stops, holds and records. %s", cfg.Loop.StateDir, root, agentReachLoopStateFix)
	}
	return nil
}

func doctorAgentReach(ctx context.Context, r *doctorReport, cfg *config.Config) {
	if codexreach.Of(nativelane.LoopAgents(cfg)...).Empty() {
		return
	}
	found := map[string]bool{}
	for _, p := range agentReachProblems(ctx, cfg) {
		found[p.Kind] = true
		if p.Kind == agentReachUnread {
			r.add("sandbox."+agentReachGit, "unavailable", "Sandbox: "+p.Text+".", p.Fix+".")
			continue
		}
		r.add("sandbox."+p.Kind, "warning", "Sandbox: "+p.Text+".", p.Fix+".")
	}
	if !found[agentReachState] {
		r.add("sandbox."+agentReachState, "ok", "The loop's Codex agent cannot write Looptender's state directory, as far as its configuration shows.", "")
	}
	if !found[agentReachGit] && !found[agentReachUnread] && len(nativelane.LoopRepos(cfg)) > 0 {
		r.add("sandbox."+agentReachGit, "ok", "The loop's Codex agent cannot write the Git folder of the loop's repositories, as far as its configuration shows.", "")
	}
}

func lanesWriteGitFolderReview(w io.Writer, cfg *config.Config, laneGit bool) {
	for _, p := range agentReachProblems(context.Background(), cfg) {
		if p.Kind != agentReachGit {
			fmt.Fprintf(w, "  Sandbox         %s.\n                  %s.\n", p.Text, p.Fix)
			continue
		}
		if laneGit {
			continue
		}
		fmt.Fprintf(w, "  Not started     %s.\n                  %s; or enable lanes with --lane-git.\n", p.Text, p.Fix)
	}
}
