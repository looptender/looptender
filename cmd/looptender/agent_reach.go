package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"time"

	"github.com/looptender/looptender/internal/codexreach"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	agentReachGit     = "git_folder"
	agentReachState   = "state_folder"
	agentReachUnread  = "git_unread"
	agentReachTimeout = 5 * time.Second
	stateReachMeans   = "the agent can change stops, holds, records and what a progress check reads"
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
	out := agentStateProblems(cfg)
	reach := codexreach.Of(nativelane.LoopAgents(cfg)...)
	if reach.Empty() {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, agentReachTimeout)
	defer cancel()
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

type stateReach struct {
	name, path, folder, role string
	loop, sure               bool
}

func (r stateReach) place() string {
	if r.role == temporaryFolderRole {
		return "outside the temporary folders"
	}
	return "outside the folders the agent can write"
}

func stateHome() string {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return "a home folder "
	}
	return "a home folder, or an XDG_STATE_HOME, "
}

func (r stateReach) setupFix() string {
	if r.loop {
		return "Choose another --directory " + r.place() + ", or other permissions for the agent"
	}
	return "Use " + stateHome() + r.place() + ", or choose other permissions for the agent"
}

func (r stateReach) loopFix() string {
	if r.loop {
		return "Looptender cannot move a state directory. Set up the loop again with loop.state_dir " + r.place() + ", or change the agent's route in the configuration so that its sandbox cannot write there"
	}
	return "Looptender cannot move this directory. Change the agent's route in the configuration so that its sandbox cannot write there, or set up the loop again with " + stateHome() + r.place()
}

func agentStateReach(cfg *config.Config) []stateReach {
	writable, unsure := sandboxedFoldersOf(cfg, nativelane.LoopAgents(cfg))
	var out []stateReach
	shared, _ := userdir.State()
	for _, r := range []stateReach{{name: "Looptender's state directory", path: shared}, {name: "this loop's state directory", path: cfg.Loop.StateDir, loop: true}} {
		if !filepath.IsAbs(r.path) {
			continue
		}
		held := false
		if r.folder, r.role, held = writable.place(r.path); held {
			r.sure = true
		} else if r.folder, r.role, held = unsure.place(r.path); !held {
			continue
		}
		if r.loop && len(out) > 0 && out[0].sure == r.sure && pathWithin(filepath.Clean(shared), filepath.Clean(r.path)) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func agentStateProblems(cfg *config.Config) []agentReachProblem {
	var out []agentReachProblem
	for _, r := range agentStateReach(cfg) {
		text := fmt.Sprintf("the loop's agent runs in a sandbox that can write %s, %q: it is inside %q, %s, so %s", r.name, r.path, r.folder, r.role, stateReachMeans)
		if !r.sure {
			text = fmt.Sprintf("the loop's agent may be able to write %s, %q: it is inside %q, %s, and the configuration does not say whether the agent may write there. If it may, %s", r.name, r.path, r.folder, r.role, stateReachMeans)
		}
		out = append(out, agentReachProblem{Kind: agentReachState, Path: r.path, Folder: r.folder, Text: text, Fix: r.loopFix()})
	}
	return out
}

func refuseAgentWritingState(cfg *config.Config) error {
	for _, r := range agentStateReach(cfg) {
		if r.sure {
			return fmt.Errorf("the agent's sandbox could write %s, %q: it is inside %q, %s, so the agent could change its own stops, holds and records. %s", r.name, r.path, r.folder, r.role, r.setupFix())
		}
	}
	return nil
}

func stateReachKnown(cfg *config.Config) (message string, known bool) {
	message = "The sandboxes of this loop's enabled routes do not let an agent write Looptender's state directory, as far as the configuration shows."
	open, observed := false, false
	for _, a := range nativelane.LoopAgents(cfg) {
		readOnly := a.Codex != nil && codexreach.Arguments(a.Codex.ExtraArgs, a.Codex.Sandbox).Widest == "read-only"
		known = known || a.BB == nil && sandboxOf(a) != sandboxNone
		observed = observed || config.ObservedOnly(a.Adapter)
		open = open || sandboxOf(a) == sandboxNone && !readOnly && !config.ObservedOnly(a.Adapter)
	}
	if observed {
		message += " The observed coordinator was not checked."
	}
	if open {
		message += " A route without a sandbox was not checked."
	}
	return message, known
}

func doctorAgentReach(ctx context.Context, r *doctorReport, cfg *config.Config) {
	found := map[string]bool{}
	for _, p := range agentReachProblems(ctx, cfg) {
		found[p.Kind] = true
		if p.Kind == agentReachUnread {
			r.add("sandbox."+agentReachGit, "unavailable", "Sandbox: "+p.Text+".", p.Fix+".")
			continue
		}
		r.add("sandbox."+p.Kind, "warning", "Sandbox: "+p.Text+".", p.Fix+".")
	}
	if message, known := stateReachKnown(cfg); known && !found[agentReachState] {
		r.add("sandbox."+agentReachState, "ok", message, "")
	}
	if !found[agentReachGit] && !found[agentReachUnread] && len(nativelane.LoopRepos(cfg)) > 0 && !codexreach.Of(nativelane.LoopAgents(cfg)...).Empty() {
		r.add("sandbox."+agentReachGit, "ok", "The loop's Codex agent cannot write the Git folder of the loop's repositories, as far as its configuration shows. Repositories below the temporary folders are not checked for this.", "")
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
