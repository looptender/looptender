package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/diskspace"
	"github.com/looptender/looptender/internal/lanedisk"
	"github.com/looptender/looptender/internal/state"
)

// lanesPRLimit bounds the pull requests read per repository. A repository
// with more is read as incomplete, so an older merged pull request is never
// mistaken for none.
const lanesPRLimit = 1000

type lanePR struct {
	Number int    `json:"number"`
	State  string `json:"state"` // OPEN, MERGED or CLOSED, as GitHub reports it
	Head   string `json:"headRefOid"`
}

type laneDiskThread struct {
	Thread   string `json:"thread"`
	Status   string `json:"status,omitempty"`
	Archived bool   `json:"archived,omitempty"`
	// Reclaimable: idle, in a reclaimable worktree. Reason says why not.
	Reclaimable bool   `json:"reclaimable"`
	Reason      string `json:"reason,omitempty"`
}

type laneDiskWorktree struct {
	Repository  int      `json:"repository"`
	Path        string   `json:"path"`
	Branch      string   `json:"branch,omitempty"`
	Head        string   `json:"head,omitempty"`
	Threads     []string `json:"threads"`
	PullRequest *lanePR  `json:"pullRequest,omitempty"`
	Bytes       int64    `json:"bytes"`
	// Freeable leaves out files linked elsewhere, which removal keeps.
	Freeable     int64  `json:"freeableBytes"`
	SizeComplete bool   `json:"sizeComplete"`
	Reclaimable  bool   `json:"reclaimable"`
	Reason       string `json:"reason,omitempty"`
}

type laneDiskCache struct {
	Thread       string `json:"thread"`
	Name         string `json:"name"`
	Path         string `json:"path"`
	Bytes        int64  `json:"bytes"`
	Freeable     int64  `json:"freeableBytes"`
	SizeComplete bool   `json:"sizeComplete"`
	Reclaimable  bool   `json:"reclaimable"`
}

type laneDiskTotals struct {
	UsedBytes            int64 `json:"usedBytes"`
	ReclaimableBytes     int64 `json:"reclaimableBytes"`
	ReclaimableWorktrees int   `json:"reclaimableWorktrees"`
	ReclaimableCaches    int   `json:"reclaimableCaches"`
}

type laneDiskInventory struct {
	SchemaVersion int                `json:"schemaVersion"`
	Outcome       string             `json:"outcome"`
	ReadAt        time.Time          `json:"readAt"`
	Complete      bool               `json:"complete"`
	Loop          string             `json:"loop"`
	StorageRoot   string             `json:"threadStorage"`
	Lanes         []laneDiskThread   `json:"lanes"`
	Worktrees     []laneDiskWorktree `json:"worktrees"`
	Caches        []laneDiskCache    `json:"caches"`
	Totals        laneDiskTotals     `json:"totals"`
	Notes         []string           `json:"notes"`
}

func lanesCommand(e env, args []string, run, listRun doctorRun) int {
	if len(args) > 0 && args[0] == "inventory" {
		return lanesInventoryCommand(e, args, run, listRun)
	}
	if len(args) > 0 && args[0] == "cleanup" {
		return lanesCleanupCommand(e, args, run, listRun, time.Now)
	}
	if len(args) > 0 {
		switch args[0] {
		case "spawn":
			return lanesSpawnCommand(e, args[1:])
		case "list":
			return lanesListCommand(e, args[1:], false)
		case "show":
			return lanesListCommand(e, args[1:], true)
		case "enable":
			return lanesEnableCommand(e, args[1:], true)
		case "disable":
			return lanesEnableCommand(e, args[1:], false)
		}
	}
	e.errf("usage: looptender lanes inventory|cleanup|spawn|list|show|enable|disable; see lanes <command> --help")
	return exitUsage
}

// lanesInventoryCommand lists, read-only, the disk a loop's lanes use and
// what of it could be freed: the worktrees of idle lanes whose pull requests
// are merged or closed with nothing unpushed or uncommitted, and those lanes'
// caches. It reuses transfer inventory's reading, adds one read-only GitHub
// listing per progress repository and measures sizes. It never removes,
// fetches, locks or writes anything.
func lanesInventoryCommand(e env, args []string, run, listRun doctorRun) int {
	fs := flag.NewFlagSet("lanes inventory", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	path := fs.String("c", "", configFlagHelp("configuration path"))
	asJSON := fs.Bool("json", false, "versioned inventory")
	base := fs.String("base", "", "local reference to compare worktrees with (default: each repository's origin/HEAD); never fetched")
	storage := fs.String("thread-storage", "", "BB thread storage directory (default: the parent of $BB_THREAD_STORAGE, else ~/.bb/thread-storage)")
	gh := fs.String("gh", "gh", "GitHub CLI used to read pull request state")
	timeout := fs.Duration("timeout", 5*time.Second, "timeout per read-only BB, Git or GitHub query (at most 30s)")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("lanes: invalid arguments; see lanes inventory --help")
		return exitUsage
	}
	if fs.NArg() != 0 || *timeout <= 0 || *timeout > 30*time.Second {
		e.errf("lanes: inventory takes no positional arguments; timeout must be greater than zero and at most 30s")
		return exitUsage
	}
	if !configDefault(e, "lanes", fs, path) {
		return exitUsage
	}
	cfg, err := config.Load(*path)
	if err != nil {
		e.errf("lanes: configuration unavailable or invalid; inspect it privately")
		return exitUsage
	}
	a := cfg.Loop.Agent
	if a.Adapter != "bb" || a.BB == nil || !transferThreadID.MatchString(a.BB.Thread) {
		e.errf("lanes: inventory requires a BB primary with a valid thread ID")
		return exitUsage
	}
	root, ok := laneStorageRoot(*storage)
	if !ok {
		e.errf("lanes: thread storage directory must be an absolute path")
		return exitUsage
	}
	ctx, cancel := context.WithTimeout(e.ctx, inventoryDeadline)
	defer cancel()
	_, r := readLaneDisk(ctx, cfg, *base, *gh, root, *timeout, run, listRun, true)
	if *asJSON {
		enc := json.NewEncoder(e.stdout)
		enc.SetIndent("", "  ")
		if enc.Encode(r) != nil {
			return exitFailed
		}
	} else {
		printLaneDiskInventory(e.stdout, r)
	}
	if !r.Complete {
		return exitFailed
	}
	return exitOK
}

func laneStorageRoot(flagValue string) (string, bool) {
	if flagValue != "" {
		return filepath.Clean(flagValue), filepath.IsAbs(flagValue)
	}
	if own := os.Getenv("BB_THREAD_STORAGE"); own != "" && filepath.IsAbs(own) {
		return filepath.Dir(filepath.Clean(own)), true
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return "", false
	}
	return filepath.Join(home, ".bb", "thread-storage"), true
}

var laneBranchName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,254}$`)
var laneCommitID = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// lanePullRequests reads, with one bounded read-only query run in the
// repository, every pull request's number, state, head branch and head
// commit. ok is false for anything that is not a complete, valid listing.
func lanePullRequests(ctx context.Context, gh, repo string, timeout time.Duration, run doctorRun) (map[string][]lanePR, bool) {
	qctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	b, err := run(qctx, gh, []string{"pr", "list", "--state", "all", "--limit", fmt.Sprint(lanesPRLimit + 1), "--json", "number,state,headRefName,headRefOid"}, map[string]string{"GH_PROMPT_DISABLED": "1", "GH_PAGER": "cat"}, repo)
	if err != nil || qctx.Err() != nil {
		return nil, false
	}
	var list []struct {
		Number int    `json:"number"`
		State  string `json:"state"`
		Branch string `json:"headRefName"`
		Head   string `json:"headRefOid"`
	}
	if json.Unmarshal(b, &list) != nil || list == nil || len(list) > lanesPRLimit {
		return nil, false
	}
	out := map[string][]lanePR{}
	for _, p := range list {
		if p.Number <= 0 || !laneBranchName.MatchString(p.Branch) || !laneCommitID.MatchString(p.Head) {
			return nil, false
		}
		switch p.State {
		case "OPEN", "MERGED", "CLOSED":
		default:
			return nil, false
		}
		out[p.Branch] = append(out[p.Branch], lanePR{Number: p.Number, State: p.State, Head: p.Head})
	}
	return out, true
}

// laneWorktreeVerdict decides, purely, whether a worktree may be freed. Every
// thread in it must be an idle lane; it has no uncommitted or untracked work;
// it is a branch with no open pull request and a merged or closed one; and
// its commit is that pull request's head or is already in the base, so
// nothing on it is unpushed. The main worktree and a configured repository
// path never are. prs is nil when pull request state is unknown.
func laneWorktreeVerdict(w inventoryWorktree, main bool, changed *int, idle map[string]bool, prs map[string][]lanePR) (bool, string, *lanePR) {
	switch {
	case main:
		return false, "the repository's main worktree", nil
	case len(w.Threads) == 0:
		return false, "no lane works in it", nil
	case w.Locked:
		return false, "locked", nil
	case w.Prunable:
		return false, "missing on disk; git worktree prune is a person's step", nil
	case w.Detached || w.Branch == "" || w.Head == "":
		return false, "detached, so no pull request to check", nil
	}
	for _, t := range w.Threads {
		if !idle[t] {
			return false, "a thread in it is not an idle lane", nil
		}
	}
	if changed == nil {
		return false, "uncommitted work could not be counted", nil
	}
	if *changed != 0 {
		return false, fmt.Sprintf("%d uncommitted or untracked files", *changed), nil
	}
	if prs == nil {
		return false, "pull request state unavailable", nil
	}
	var done *lanePR
	for _, p := range prs[w.Branch] {
		p := p
		switch {
		case p.State == "OPEN":
			return false, fmt.Sprintf("pull request #%d is open", p.Number), &p
		case done == nil || p.Head == w.Head:
			done = &p
		}
	}
	if done == nil {
		return false, "no pull request for its branch", nil
	}
	if done.Head != w.Head && (w.Ahead == nil || *w.Ahead != 0) {
		return false, fmt.Sprintf("its commit is neither pull request #%d's head nor in the base: possibly unpushed", done.Number), done
	}
	return true, "", done
}

// buildLaneDiskInventory turns a transfer inventory and pull request
// listings into the lane disk inventory, counting changed files and
// measuring sizes unless measure is false. prs is keyed by 1-based
// repository index.
func buildLaneDiskInventory(ctx context.Context, inv transferInventory, prs map[int]map[string][]lanePR, root string, measure bool) laneDiskInventory {
	r := laneDiskInventory{SchemaVersion: 1, Outcome: "lanes_inventory", ReadAt: inv.ReadAt, Complete: inv.Complete, Loop: inv.Loop, StorageRoot: root, Lanes: []laneDiskThread{}, Worktrees: []laneDiskWorktree{}, Caches: []laneDiskCache{}, Notes: []string{}}
	r.Notes = append(r.Notes, inv.Notes...)
	incomplete := func(note string) {
		r.Complete = false
		for _, n := range r.Notes {
			if n == note {
				return
			}
		}
		r.Notes = append(r.Notes, note)
	}
	// One measurer: a file linked into several trees is counted once.
	var sizes lanedisk.Measurer
	idle := map[string]bool{}
	for _, l := range inv.Lanes {
		idle[l.Thread] = l.Available && l.Status == "idle"
	}
	reclaimableTree := map[string]bool{}
	for _, repo := range inv.Repositories {
		list, known := prs[repo.Index]
		if repo.Available && !known {
			incomplete(fmt.Sprintf("Pull requests of progress repository %d could not be read; none of its worktrees is reclaimable.", repo.Index))
		}
		for j, w := range repo.Worktrees {
			if len(w.Threads) == 0 {
				continue
			}
			lw := laneDiskWorktree{Repository: repo.Index, Path: w.Path, Branch: w.Branch, Head: w.Head, Threads: w.Threads}
			var changed *int
			if !w.Prunable {
				qctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				if n, err := state.ChangedCount(qctx, w.Path); err == nil {
					changed = &n
				}
				cancel()
			}
			lw.Reclaimable, lw.Reason, lw.PullRequest = laneWorktreeVerdict(w, j == 0, changed, idle, list)
			if !w.Prunable && measure {
				u := sizes.Measure(ctx, w.Path)
				lw.Bytes, lw.Freeable, lw.SizeComplete = u.Bytes, u.Freeable, u.Complete
				if !lw.SizeComplete {
					incomplete("At least one size is a lower bound: part of a tree could not be read in time.")
				}
			}
			for _, t := range w.Threads {
				if t == inv.Target.Thread {
					lw.Reclaimable, lw.Reason = false, "the loop's own thread works in it"
				}
			}
			if lw.Reclaimable {
				reclaimableTree[w.Path] = true
			}
			r.Worktrees = append(r.Worktrees, lw)
		}
	}
	for _, l := range inv.Lanes {
		t := laneDiskThread{Thread: l.Thread, Status: l.Status, Archived: l.Archived}
		switch {
		case !l.Available:
			t.Reason = "not verified through BB"
		case l.Status != "idle":
			t.Reason = "not idle (" + l.Status + ")"
		case l.Workspace != "inside" || l.Worktree == "":
			t.Reason = "not in a worktree of a progress repository, so no pull request to check"
		case !reclaimableTree[l.Worktree]:
			t.Reason = "its worktree is not reclaimable"
		default:
			t.Reclaimable = true
		}
		r.Lanes = append(r.Lanes, t)
		for _, c := range lanedisk.Caches(root, l.Thread) {
			lc := laneDiskCache{Thread: l.Thread, Name: c.Name, Path: c.Path, Reclaimable: t.Reclaimable}
			if measure {
				u := sizes.Measure(ctx, c.Path)
				lc.Bytes, lc.Freeable, lc.SizeComplete = u.Bytes, u.Freeable, u.Complete
			}
			if measure && !lc.SizeComplete {
				incomplete("At least one size is a lower bound: part of a tree could not be read in time.")
			}
			r.Caches = append(r.Caches, lc)
		}
	}
	sort.SliceStable(r.Caches, func(i, j int) bool { return r.Caches[i].Path < r.Caches[j].Path })
	for _, w := range r.Worktrees {
		r.Totals.UsedBytes += w.Bytes
		if w.Reclaimable {
			r.Totals.ReclaimableBytes += w.Freeable
			r.Totals.ReclaimableWorktrees++
		}
	}
	for _, c := range r.Caches {
		r.Totals.UsedBytes += c.Bytes
		if c.Reclaimable {
			r.Totals.ReclaimableBytes += c.Freeable
			r.Totals.ReclaimableCaches++
		}
	}
	r.Notes = append(r.Notes,
		"Reclaimable: an idle lane's worktree whose branch has no open pull request and a merged or closed one, with no uncommitted or untracked files, whose commit is that pull request's head or already in the base; and that lane's caches.",
		"Sizes are allocated space, each file counted once. Reclaimable leaves out files with another hard link, which removal would not free, so it is a lower bound.",
		"Caches are only the directories named gocache, npm-cache and pip-cache directly in a lane's thread storage. Thread history, transcripts, notes and memory are never counted or removed.",
		"Read-only: nothing was removed, fetched or written.",
	)
	return r
}

func printLaneDiskInventory(w io.Writer, r laneDiskInventory) {
	completeness := "complete"
	if !r.Complete {
		completeness = "incomplete"
	}
	fmt.Fprintf(w, "Lane disk of loop %s (%s, read %s)\n", r.Loop, completeness, r.ReadAt.Format(time.RFC3339))
	fmt.Fprintf(w, "Used %s · reclaimable %s (%d worktrees, %d caches)\n", diskspace.Size(uint64(r.Totals.UsedBytes)), diskspace.Size(uint64(r.Totals.ReclaimableBytes)), r.Totals.ReclaimableWorktrees, r.Totals.ReclaimableCaches)
	for _, l := range r.Lanes {
		verdict := "reclaimable"
		if !l.Reclaimable {
			verdict = "kept: " + l.Reason
		}
		fmt.Fprintf(w, "Lane %s  %s  %s\n", l.Thread, l.Status, verdict)
	}
	for _, t := range r.Worktrees {
		verdict := "reclaimable"
		if !t.Reclaimable {
			verdict = "kept: " + t.Reason
		}
		pr := "no pull request"
		if t.PullRequest != nil {
			pr = fmt.Sprintf("#%d %s", t.PullRequest.Number, t.PullRequest.State)
		}
		fmt.Fprintf(w, "  worktree %s  %s  %s  %s  %s\n", t.Path, t.Branch, pr, laneSize(t.Bytes, t.SizeComplete), verdict)
	}
	for _, c := range r.Caches {
		verdict := "reclaimable"
		if !c.Reclaimable {
			verdict = "kept with its lane"
		}
		fmt.Fprintf(w, "  cache %s  %s  %s\n", c.Path, laneSize(c.Bytes, c.SizeComplete), verdict)
	}
	for _, n := range r.Notes {
		fmt.Fprintf(w, "Note: %s\n", n)
	}
}

func laneSize(n int64, complete bool) string {
	s := diskspace.Size(uint64(n))
	if !complete {
		s = "at least " + s
	}
	return s
}
