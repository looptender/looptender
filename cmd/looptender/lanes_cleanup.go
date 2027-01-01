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
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/codexreach"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/diskspace"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/gitexec"
	"github.com/looptender/looptender/internal/lanedisk"
	"github.com/looptender/looptender/internal/nativelane"
)

const (
	laneCleanupMaxWorktrees = 200
	laneCleanupMaxCaches    = 600
	laneCleanupTimeout      = 3 * time.Minute
)

type laneCleanupWorktree struct {
	Repository  string   `json:"repository"`
	Path        string   `json:"path"`
	Branch      string   `json:"branch"`
	Head        string   `json:"head"`
	Threads     []string `json:"threads"`
	PullRequest int      `json:"pullRequest"`
	Bytes       int64    `json:"bytes"`
}

type laneCleanupCache struct {
	Thread string `json:"thread"`
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
}

type laneCleanupSpec struct {
	ReadAt           time.Time             `json:"readAt"`
	ThreadStorage    string                `json:"threadStorage"`
	UsedBytes        int64                 `json:"usedBytes"`
	ReclaimableBytes int64                 `json:"reclaimableBytes"`
	Worktrees        []laneCleanupWorktree `json:"worktrees"`
	Caches           []laneCleanupCache    `json:"caches"`
}

func (s *laneCleanupSpec) valid() bool {
	if s == nil || s.ReadAt.IsZero() || !filepath.IsAbs(s.ThreadStorage) || len(s.Worktrees)+len(s.Caches) == 0 || len(s.Worktrees) > laneCleanupMaxWorktrees || len(s.Caches) > laneCleanupMaxCaches {
		return false
	}
	if s.UsedBytes < 0 || s.ReclaimableBytes < 0 || s.UsedBytes < s.ReclaimableBytes {
		return false
	}
	var sum int64
	for _, w := range s.Worktrees {
		if w.Bytes < 0 || sum > s.ReclaimableBytes {
			return false
		}
		sum += w.Bytes
	}
	for _, c := range s.Caches {
		if c.Bytes < 0 || sum > s.ReclaimableBytes {
			return false
		}
		sum += c.Bytes
	}
	if sum != s.ReclaimableBytes {
		return false
	}
	for _, w := range s.Worktrees {
		if !filepath.IsAbs(w.Repository) || !filepath.IsAbs(w.Path) || !laneBranchName.MatchString(w.Branch) || !laneCommitID.MatchString(w.Head) || samePath(w.Repository, w.Path) {
			return false
		}
	}
	for _, c := range s.Caches {
		if !lanedisk.IsCachePath(s.ThreadStorage, c.Path) || !transferThreadID.MatchString(c.Thread) || filepath.Base(filepath.Dir(c.Path)) != c.Thread {
			return false
		}
	}
	return true
}

func laneCleanupSpecFrom(r laneDiskInventory, repos map[int]string) laneCleanupSpec {
	s := laneCleanupSpec{ReadAt: r.ReadAt, ThreadStorage: r.StorageRoot, UsedBytes: r.Totals.UsedBytes, Worktrees: []laneCleanupWorktree{}, Caches: []laneCleanupCache{}}
	for _, w := range r.Worktrees {
		if w.Reclaimable && w.PullRequest != nil {
			s.Worktrees = append(s.Worktrees, laneCleanupWorktree{Repository: repos[w.Repository], Path: w.Path, Branch: w.Branch, Head: w.Head, Threads: w.Threads, PullRequest: w.PullRequest.Number, Bytes: w.Freeable})
			s.ReclaimableBytes += w.Freeable
		}
	}
	for _, c := range r.Caches {
		if c.Reclaimable {
			s.Caches = append(s.Caches, laneCleanupCache{Thread: c.Thread, Path: c.Path, Bytes: c.Freeable})
			s.ReclaimableBytes += c.Freeable
		}
	}
	return s
}

func inventoryRepoPaths(inv transferInventory) map[int]string {
	m := map[int]string{}
	for _, r := range inv.Repositories {
		m[r.Index] = r.Path
	}
	return m
}

func lanesCleanupCommand(e env, args []string, run, listRun doctorRun, nowFn func() time.Time) int {
	fs := flag.NewFlagSet("lanes cleanup", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	path := fs.String("c", "", configFlagHelp("configuration path"))
	request := fs.Bool("request", false, "file the listed items for a person to approve in looptender's panel; removes nothing")
	asJSON := fs.Bool("json", false, "versioned result")
	base := fs.String("base", "", "local reference to compare worktrees with (default: each repository's origin/HEAD); never fetched")
	storage := fs.String("thread-storage", "", "BB thread storage directory (default: the parent of $BB_THREAD_STORAGE, else ~/.bb/thread-storage)")
	gh := fs.String("gh", "gh", "GitHub CLI used to read pull request state")
	timeout := fs.Duration("timeout", 5*time.Second, "timeout per read-only BB, Git or GitHub query (at most 30s)")
	panelDir := fs.String("panel-dir", "", "panel state directory that holds requests (default: the panel's own)")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("lanes: invalid arguments; see lanes cleanup --help")
		return exitUsage
	}
	if fs.NArg() != 0 || *timeout <= 0 || *timeout > 30*time.Second {
		e.errf("lanes: cleanup takes no positional arguments; timeout must be greater than zero and at most 30s")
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
	if refuseChangedConfig(e, cfg, "lanes cleanup") {
		return exitFailed
	}
	a := cfg.Loop.Agent
	if a.Adapter != "bb" || a.BB == nil || !transferThreadID.MatchString(a.BB.Thread) {
		e.errf("lanes: cleanup requires a BB primary with a valid thread ID")
		return exitUsage
	}
	root, ok := laneStorageRoot(*storage)
	if !ok {
		e.errf("lanes: thread storage directory must be an absolute path")
		return exitUsage
	}
	ctx, cancel := context.WithTimeout(e.ctx, inventoryDeadline)
	defer cancel()
	inv, r := readLaneDisk(ctx, cfg, *base, *gh, root, *timeout, run, listRun, true)
	spec := laneCleanupSpecFrom(r, inventoryRepoPaths(inv))
	out := struct {
		SchemaVersion int             `json:"schemaVersion"`
		Outcome       string          `json:"outcome"`
		Complete      bool            `json:"complete"`
		Loop          string          `json:"loop"`
		Cleanup       laneCleanupSpec `json:"cleanup"`
		Request       string          `json:"request,omitempty"`
		Notes         []string        `json:"notes"`
	}{SchemaVersion: 1, Outcome: "dry_run", Complete: r.Complete, Loop: r.Loop, Cleanup: spec, Notes: r.Notes}
	if *request {
		switch {
		case len(spec.Worktrees)+len(spec.Caches) == 0:
			out.Outcome = "nothing_to_request"
		case len(spec.Worktrees) > laneCleanupMaxWorktrees || len(spec.Caches) > laneCleanupMaxCaches:
			e.errf("lanes: more than %d worktrees or %d caches; free some first", laneCleanupMaxWorktrees, laneCleanupMaxCaches)
			return exitFailed
		default:
			id, err := fileLaneCleanupRequest(cfg, *path, panelClientsDir(*panelDir), spec, nowFn().UTC())
			if err != nil {
				e.errf("lanes: the cleanup request could not be filed: %v", err)
				return exitFailed
			}
			out.Outcome, out.Request = "requested", id
		}
	}
	if *asJSON {
		enc := json.NewEncoder(e.stdout)
		enc.SetIndent("", "  ")
		if enc.Encode(out) != nil {
			return exitFailed
		}
		return exitOK
	}
	w := e.stdout
	fmt.Fprintf(w, "Lane cleanup for loop %s: %s in %d worktrees and %d caches could be freed (of %s used by lanes).\n", r.Loop, diskspace.Size(uint64(spec.ReclaimableBytes)), len(spec.Worktrees), len(spec.Caches), diskspace.Size(uint64(spec.UsedBytes)))
	for _, t := range spec.Worktrees {
		fmt.Fprintf(w, "  worktree %s  %s  #%d  %s\n", t.Path, t.Branch, t.PullRequest, diskspace.Size(uint64(t.Bytes)))
	}
	for _, c := range spec.Caches {
		fmt.Fprintf(w, "  cache %s  %s\n", c.Path, diskspace.Size(uint64(c.Bytes)))
	}
	if !r.Complete {
		fmt.Fprintln(w, "The inventory is incomplete; see lanes inventory. Only what it could verify is listed.")
	}
	switch out.Outcome {
	case "requested":
		fmt.Fprintf(w, "Request %s filed. A person approves it in looptender's panel, opened from a terminal outside BB. Nothing was removed.\n", out.Request)
	case "nothing_to_request":
		fmt.Fprintln(w, "Nothing is reclaimable, so no request was filed. Nothing was removed.")
	default:
		fmt.Fprintln(w, "Dry run: nothing was removed. Add --request to ask a person to free these in looptender's panel.")
	}
	return exitOK
}

func readLaneDisk(ctx context.Context, cfg *config.Config, base, gh, root string, timeout time.Duration, run, listRun doctorRun, measure bool) (transferInventory, laneDiskInventory) {
	inv := collectTransferInventory(ctx, cfg, base, timeout, run, listRun)
	prs := map[int]map[string][]lanePR{}
	for _, repo := range inv.Repositories {
		if !repo.Available {
			continue
		}
		if list, ok := lanePullRequests(ctx, gh, repo.Path, timeout, listRun); ok {
			prs[repo.Index] = list
		}
	}
	return inv, buildLaneDiskInventory(ctx, inv, prs, root, measure)
}

func fileLaneCleanupRequest(cfg *config.Config, configPath, dir string, spec laneCleanupSpec, now time.Time) (string, error) {
	if dir == "" {
		return "", errors.New("no panel state directory")
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil {
		return "", errors.New("loop controls unreadable")
	}
	abs, err := filepath.Abs(configPath)
	if err != nil {
		return "", err
	}
	id, err := newHandoffRequestID()
	if err != nil {
		return "", errors.New("no random source")
	}
	name, _ := inheritedName(cfg)
	if name == cfg.Loop.Name {
		name = ""
	}
	req := handoffRequest{
		ID:          id,
		Kind:        handoffKindLaneCleanup,
		Status:      handoffStatusPending,
		CreatedAt:   now,
		ExpiresAt:   now.Add(handoffRequestTTL),
		RequestedBy: strings.TrimSpace(os.Getenv("BB_THREAD_ID")),
		Predecessor: handoffPredecessor{Loop: cfg.Loop.Name, DisplayName: name, ConfigPath: abs, StateDir: cfg.Loop.StateDir, ControlDigest: controlDigest(ctl)},
		LaneCleanup: &spec,
	}
	req.Digest = req.ComputeDigest()
	if !req.Valid(now) {
		return "", errors.New("the request is not valid")
	}
	return id, addPendingHandoffRequest(dir, req, now)
}

type laneCleanupOutcome struct {
	Freed          int64
	Worktrees      int
	Caches         int
	Kept           []string
	CompleteReread bool
}

func runLaneCleanup(ctx context.Context, spec laneCleanupSpec, fresh laneDiskInventory, repos map[int]string, removeTree func(ctx context.Context, repo, path string) error) laneCleanupOutcome {
	o := laneCleanupOutcome{CompleteReread: fresh.Complete}
	trees := map[string]laneDiskWorktree{}
	for _, w := range fresh.Worktrees {
		trees[w.Path] = w
	}
	caches := map[string]laneDiskCache{}
	for _, c := range fresh.Caches {
		caches[c.Path] = c
	}
	for _, w := range spec.Worktrees {
		f, ok := trees[w.Path]
		switch {
		case !ok || !f.Reclaimable:
			reason := "no longer listed"
			if ok {
				reason = f.Reason
			}
			o.Kept = append(o.Kept, fmt.Sprintf("worktree %s: %s", w.Path, reason))
			continue
		case f.Head != w.Head || f.Branch != w.Branch:
			o.Kept = append(o.Kept, fmt.Sprintf("worktree %s: its commit or branch changed since the request", w.Path))
			continue
		case !sameThreads(f.Threads, w.Threads):
			o.Kept = append(o.Kept, fmt.Sprintf("worktree %s: the lanes working in it changed since the request", w.Path))
			continue
		}
		repo := repos[f.Repository]
		if repo == "" {
			o.Kept = append(o.Kept, fmt.Sprintf("worktree %s: its progress repository is not configured", w.Path))
			continue
		}
		err := removeTree(ctx, repo, w.Path)
		if exposed := (*codexreach.Exposure)(nil); errors.As(err, &exposed) {
			o.Kept = append(o.Kept, fmt.Sprintf("worktree %s: %s. %s, or remove the worktree yourself", w.Path, exposed.Found(), exposed.Fix()))
			continue
		}
		if refused := (*gitexec.Refusal)(nil); errors.As(err, &refused) {
			o.Kept = append(o.Kept, fmt.Sprintf("worktree %s: %s. %s, or remove the worktree yourself", w.Path, refused.Reason, refused.Fix))
			continue
		}
		if err != nil {
			o.Kept = append(o.Kept, fmt.Sprintf("worktree %s: git worktree remove refused it", w.Path))
			continue
		}
		o.Freed += w.Bytes
		o.Worktrees++
	}
	for _, c := range spec.Caches {
		f, ok := caches[c.Path]
		if !ok || !f.Reclaimable {
			o.Kept = append(o.Kept, fmt.Sprintf("cache %s: its lane is no longer reclaimable", c.Path))
			continue
		}
		if !realDirectoryUnder(spec.ThreadStorage, c.Path) || !lanedisk.IsCachePath(fresh.StorageRoot, c.Path) || !samePath(fresh.StorageRoot, spec.ThreadStorage) {
			o.Kept = append(o.Kept, fmt.Sprintf("cache %s: no longer a cache directory", c.Path))
			continue
		}
		if err := os.RemoveAll(c.Path); err != nil {
			o.Kept = append(o.Kept, fmt.Sprintf("cache %s: could not be removed in full", c.Path))
			continue
		}
		o.Freed += c.Bytes
		o.Caches++
	}
	return o
}

func sameThreads(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

func realDirectoryUnder(root, p string) bool {
	fi, err := os.Lstat(p)
	if err != nil || !fi.IsDir() {
		return false
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return false
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(p)
	return err == nil && filepath.Clean(resolved) == filepath.Join(resolvedRoot, rel)
}

func cleanupReach(cfg *config.Config, inv transferInventory) codexreach.Set {
	reach := codexreach.Of(nativelane.LoopAgents(cfg)...)
	for _, t := range append([]inventoryThread{inv.Target}, inv.Lanes...) {
		if t.Provider == "codex" {
			reach.AddThread(t.Path)
		}
	}
	return reach
}

func gitWorktreeRemove(ctx context.Context, reach codexreach.Set, repo, path string) error {
	for _, dir := range []string{repo, path} {
		if err := reach.Repository(dir, gitReader(ctx, dir)); err != nil {
			return err
		}
	}
	main, err := gitexec.SharedFolder(repo)
	if err != nil {
		return err
	}
	tree, err := gitexec.SharedFolder(path)
	if err != nil {
		return err
	}
	if !tree.Linked || tree.Folder != main.Folder {
		return &gitexec.Refusal{Reason: "it is not a worktree of the loop's repository", Fix: "Check the repository the loop's progress settings name"}
	}
	env := append(gitexec.WithoutRepository(envvar.WithoutSupervisorSession(os.Environ())), "GIT_COMMON_DIR="+main.Folder)
	run := func(args ...string) (string, string, error) {
		cmd := gitexec.Progress(ctx, env, args...)
		var stdout, stderr strings.Builder
		cmd.WaitDelay = time.Second
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		return stdout.String(), stderr.String(), err
	}
	listing, _, err := run("-C", main.Folder, "config", "--list", "--show-scope", "-z")
	if err != nil {
		return err
	}
	if err := gitexec.OwnSettings(listing, func() (string, error) {
		file := filepath.Join(tree.Own, "config.worktree")
		if _, err := os.Lstat(file); err != nil {
			return "", err
		}
		own, _, err := run("-C", main.Folder, "config", "--file", file, "--no-includes", "--list", "-z")
		return own, err
	}); err != nil {
		return err
	}
	filters, err := gitexec.Filters(listing, true)
	if err != nil {
		return err
	}
	programs, _, err := run("-C", main.Folder, "--exec-path")
	if err != nil {
		return err
	}
	reach = reach.WithTemporaryFolders()
	places := gitexec.Places{Folders: []string{repo, main.Folder, path}, Writable: reach.Holding, Note: reach.Note, Programs: gitexec.ProgramFolders(programs)}
	if filepath.Base(main.Folder) == ".git" {
		places.Folders = append(places.Folders, filepath.Dir(main.Folder))
	}
	var args []string
	refused := map[string]*gitexec.Refusal{}
	for _, f := range filters {
		if !f.Personal {
			args = append(args, f.Off()...)
		} else if why := f.Refused(places, "clean", "process"); why != nil {
			refused[f.Name] = why
			args = append(args, f.Stop()...)
		} else {
			args = append(args, f.Pin()...)
		}
	}
	_, said, err := run(append(args, "-C", main.Folder, "worktree", "remove", "--", tree.Top)...)
	if err != nil {
		for name, why := range refused {
			if strings.Contains(said, "'"+name+"'") {
				return why
			}
		}
	}
	return err
}

func (c *panelChanges) prepareLaneCleanup(session, id, action string, req handoffRequest, now time.Time) panelChangeReply {
	spec := req.LaneCleanup
	label := req.Predecessor.Loop
	if req.Predecessor.DisplayName != "" {
		label = req.Predecessor.DisplayName
	}
	p := panelPreview{
		Action:    action,
		Key:       id,
		ExpiresAt: now.Add(panelHoldFormTTL),
		Lines:     []dockText{},
		Lost:      "looptender could not confirm whether this cleanup ran. Refresh the panel before doing anything else.",
		Refused:   "The panel refused this request before doing anything. Nothing was removed.",
	}
	add := func(s string) { p.Lines = append(p.Lines, txt(s)) }
	if action != panelHandoffReject {
		cfg, _, refused := c.loadVerifiedHandoffPredecessor(req)
		if refused != nil {
			return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "The loop this request names is not registered with that configuration and state directory. Nothing was removed."}}
		}
		if record, changed := configChanged(cfg); changed {
			return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: record.note() + " Nothing was removed."}}
		}
	}
	if action == panelHandoffReject {
		p.Title = "Reject lane cleanup for " + label + "?"
		p.Confirm = "Reject request"
		add("Rejects this request. Nothing is removed.")
	} else {
		p.Title = "Free " + diskspace.Size(uint64(spec.ReclaimableBytes)) + " from " + label + "'s finished lanes?"
		p.Confirm = "Free " + diskspace.Size(uint64(spec.ReclaimableBytes))
		add("Thread storage: " + spec.ThreadStorage)
		add(fmt.Sprintf("%d worktrees and %d caches, measured %s.", len(spec.Worktrees), len(spec.Caches), spec.ReadAt.Local().Format("Jan 2 15:04")))
		const shown = 8
		for i, w := range spec.Worktrees {
			if i == shown {
				add(fmt.Sprintf("and %d more worktrees", len(spec.Worktrees)-shown))
				break
			}
			add(fmt.Sprintf("Worktree %s · %s · #%d · %s", w.Path, w.Branch, w.PullRequest, diskspace.Size(uint64(w.Bytes))))
		}
		add("Approving reads the lanes again and frees only items still reclaimable: worktrees with git worktree remove, never forced, and the listed caches. Thread history, transcripts, notes and memory are not touched.")
	}
	value, err := panelRandom(32)
	if err != nil {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "A review could not be prepared. Nothing was changed."}}
	}
	c.keep(value, panelForm{session: session, key: id, action: action, expires: p.ExpiresAt, handoff: &panelHandoffReview{ID: id, Kind: req.Kind, RequestDigest: req.Digest, ControlDigest: req.Predecessor.ControlDigest}})
	p.Form = value
	return panelChangeReply{Preview: &p}
}

func (c *panelChanges) executeLaneCleanup(dir string, req handoffRequest, now time.Time) panelResult {
	ctx, cancel := context.WithTimeout(c.ctx, laneCleanupTimeout)
	defer cancel()
	cfg, _, refused := c.loadVerifiedHandoffPredecessor(req)
	if refused != nil {
		return panelResult{Outcome: "refused", Text: "The loop this request names is not registered with that configuration and state directory. Nothing was removed."}
	}
	if cfg.Loop.Agent.Adapter != "bb" || cfg.Loop.Agent.BB == nil {
		return panelResult{Outcome: "refused", Text: "The loop's primary is no longer a BB thread. Nothing was removed."}
	}
	if record, changed := configChanged(cfg); changed {
		return panelResult{Outcome: "refused", Text: record.note() + " Nothing was removed."}
	}
	run, listRun := c.laneRun, c.laneRun
	if run == nil {
		run, listRun = doctorExec, doctorExecLimit(inventoryListLimit)
	}
	inv, fresh := readLaneDisk(ctx, cfg, "", "gh", req.LaneCleanup.ThreadStorage, 10*time.Second, run, listRun, false)
	removeTree := c.laneRemove
	if removeTree == nil {
		reach := cleanupReach(cfg, inv)
		removeTree = func(ctx context.Context, repo, path string) error {
			return gitWorktreeRemove(ctx, reach, repo, path)
		}
	}
	o := runLaneCleanup(ctx, *req.LaneCleanup, fresh, inventoryRepoPaths(inv), removeTree)
	if err := resolveHandoffRequestWithRetry(dir, req.ID, req.Digest, handoffStatusApproved, "", "", "", now); err != nil {
		o.Kept = append(o.Kept, "the request could not be marked approved; refresh the panel")
	}
	text := fmt.Sprintf("Freed about %s: %d worktrees and %d caches.", diskspace.Size(uint64(o.Freed)), o.Worktrees, o.Caches)
	if len(o.Kept) > 0 {
		text += fmt.Sprintf(" Kept %d: %s.", len(o.Kept), strings.Join(o.Kept, "; "))
	}
	outcome := "done"
	if o.Worktrees+o.Caches == 0 {
		outcome = "refused"
	}
	return panelResult{Outcome: outcome, Text: text}
}

type dockLaneDisk struct {
	UsedBytes        int64     `json:"usedBytes"`
	ReclaimableBytes int64     `json:"reclaimableBytes"`
	Used             string    `json:"used"`
	Reclaimable      string    `json:"reclaimable"`
	Loops            int       `json:"loops"`
	MeasuredAt       time.Time `json:"measuredAt"`
}

func projectDockLaneDisk(reqs []handoffRequest) *dockLaneDisk {
	latest := map[string]*laneCleanupSpec{}
	type item struct {
		bytes int64
		at    time.Time
	}
	items := map[string]item{}
	note := func(p string, n int64, at time.Time) {
		if cur, ok := items[p]; !ok || at.After(cur.at) {
			items[p] = item{n, at}
		}
	}
	for _, r := range reqs {
		if r.Kind != handoffKindLaneCleanup || r.LaneCleanup == nil {
			continue
		}
		s := r.LaneCleanup
		key := r.Predecessor.Loop + "\x00" + r.Predecessor.ConfigPath
		if cur := latest[key]; cur == nil || s.ReadAt.After(cur.ReadAt) {
			latest[key] = s
		}
		for _, w := range s.Worktrees {
			note(filepath.Clean(w.Path), max(w.Bytes, 0), s.ReadAt)
		}
		for _, c := range s.Caches {
			note(filepath.Clean(c.Path), max(c.Bytes, 0), s.ReadAt)
		}
	}
	if len(latest) == 0 {
		return nil
	}
	d := &dockLaneDisk{Loops: len(latest)}
	for _, s := range latest {
		d.UsedBytes += max(s.UsedBytes, 0)
		if d.MeasuredAt.IsZero() || s.ReadAt.Before(d.MeasuredAt) {
			d.MeasuredAt = s.ReadAt
		}
	}
	for _, it := range items {
		d.ReclaimableBytes += it.bytes
	}
	d.UsedBytes = max(d.UsedBytes, d.ReclaimableBytes)
	d.Used, d.Reclaimable = diskspace.Size(uint64(d.UsedBytes)), diskspace.Size(uint64(d.ReclaimableBytes))
	return d
}
