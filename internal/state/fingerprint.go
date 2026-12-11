package state

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/looptender/looptender/internal/envvar"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	FingerprintTimeout = 60 * time.Second
	gitTimeout         = 30 * time.Second
	gitWaitDelay       = 2 * time.Second
)

const fingerprintPrefix = "kg3"

const GitBackedOff = "backed_off"

type UnreadTree struct {
	Key          string `json:"key"`
	Path         string `json:"path"`
	Repository   int    `json:"repository"`
	Repositories int    `json:"repositories"`
	Worktree     int    `json:"worktree"`
	Code         string `json:"code"`
}

func (u UnreadTree) Problem() *GitProgressError {
	return &GitProgressError{Code: u.Code, Repository: u.Repository, Repositories: u.Repositories, Worktree: u.Worktree}
}

type ProgressRead struct {
	Fingerprint string
	Unread      []UnreadTree
	NextStart   string
}

type ReadPlan struct {
	LeaveOut map[string]bool
	StartAt  string
}

func Fingerprint(repositories []string) (string, error) {
	return FingerprintContext(context.Background(), repositories)
}

func FingerprintContext(ctx context.Context, repositories []string) (string, error) {
	r, err := ReadProgress(ctx, repositories, ReadPlan{})
	if err != nil {
		return "", err
	}
	if len(r.Unread) > 0 {
		return "", r.Unread[0].Problem()
	}
	return r.Fingerprint, nil
}

func treeKey(path string) string {
	key := sha256.Sum256([]byte(path))
	return hex.EncodeToString(key[:8])
}

func distinctRepositories(repositories []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, repo := range repositories {
		if clean := filepath.Clean(repo); !seen[clean] {
			seen[clean] = true
			out = append(out, repo)
		}
	}
	return out
}

func ReadProgress(ctx context.Context, repositories []string, plan ReadPlan) (ProgressRead, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return ProgressRead{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, FingerprintTimeout)
	defer cancel()
	repos := distinctRepositories(repositories)
	var unread []UnreadTree
	var trees []listedTree
	for i, repo := range repos {
		listed, err := listTrees(ctx, repo)
		if err != nil {
			var g *GitProgressError
			if !errors.As(err, &g) {
				g = gitFailure(GitRepositoryUnreadable, 0, err)
			}
			g.Repository, g.Repositories = i+1, len(repos)
			if g.Code == GitTimedOut && ctx.Err() != nil {
				g.Code = GitReadingUnfinished
			}
			return ProgressRead{}, g
		}
		for _, tree := range listed {
			tree.repository, tree.repositories, tree.key = i+1, len(repos), treeKey(tree.path)
			if plan.LeaveOut[tree.key] {
				unread = append(unread, tree.unread(GitBackedOff))
				continue
			}
			trees = append(trees, tree)
		}
	}
	trees = startingAt(trees, plan.StartAt)
	results := digestTrees(ctx, trees)
	missing, next := 0, ""
	digests := map[string]string{}
	for k, tree := range trees {
		r := results[k]
		switch {
		case r.missing:
			missing++
		case r.code != "":
			unread = append(unread, tree.unread(r.code))
			if r.code == GitReadingUnfinished && next == "" {
				next = tree.key
			}
		default:
			digests[tree.key] = r.digest
		}
	}
	sort.SliceStable(unread, func(a, b int) bool {
		if unread[a].Repository != unread[b].Repository {
			return unread[a].Repository < unread[b].Repository
		}
		return unread[a].Worktree < unread[b].Worktree
	})
	return ProgressRead{Fingerprint: parsed{missing: missing, digests: digests}.String(), Unread: unread, NextStart: next}, nil
}

func startingAt(trees []listedTree, key string) []listedTree {
	for k, tree := range trees {
		if key != "" && tree.key == key {
			return append(append([]listedTree{}, trees[k:]...), trees[:k]...)
		}
	}
	return trees
}

func CarryUnread(previous, current string, unread []UnreadTree) string {
	if len(unread) == 0 {
		return current
	}
	was, wasOK := parseFingerprint(previous)
	is, isOK := parseFingerprint(current)
	if !wasOK || !isOK {
		return current
	}
	for _, u := range unread {
		if digest, ok := was.digests[u.Key]; ok {
			is.digests[u.Key] = digest
		}
	}
	return is.String()
}

var fingerprintWorkers = 4

var treeTimeout = 20 * time.Second

var readTreeDigest = treeDigest

type treeResult struct {
	digest  string
	code    string
	missing bool
}

func digestTrees(ctx context.Context, trees []listedTree) []treeResult {
	results := make([]treeResult, len(trees))
	if len(trees) == 0 {
		return results
	}
	next := make(chan int)
	var wg sync.WaitGroup
	workers := min(max(fingerprintWorkers, 1), len(trees))
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := range next {
				results[k] = readTree(ctx, trees[k])
			}
		}()
	}
	for k := range trees {
		next <- k
	}
	close(next)
	wg.Wait()
	return results
}

func readTree(ctx context.Context, tree listedTree) treeResult {
	if ctx.Err() != nil {
		return treeResult{code: GitReadingUnfinished}
	}
	ownDeadline := time.Now().Add(treeTimeout)
	outer, bounded := ctx.Deadline()
	own := !bounded || ownDeadline.Before(outer)
	tctx, cancel := context.WithDeadline(ctx, ownDeadline)
	defer cancel()
	stopped := func(err error) (string, bool) {
		if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
			return "", false
		}
		if cause := tctx.Err(); cause != nil && (!own || errors.Is(cause, context.Canceled)) {
			return GitReadingUnfinished, true
		}
		return GitTimedOut, true
	}
	code, missing, err := treeProblem(tctx, tree)
	if c, ok := stopped(err); ok {
		return treeResult{code: c}
	}
	if missing || code != "" {
		return treeResult{code: code, missing: missing}
	}
	digest, err := readTreeDigest(tctx, tree.path)
	if err == nil {
		return treeResult{digest: digest}
	}
	if code, ok := stopped(err); ok {
		return treeResult{code: code}
	}
	var g *GitProgressError
	if errors.As(err, &g) {
		return treeResult{code: g.Code}
	}
	return treeResult{code: GitWorktreeCommandFailed}
}

func treeDigest(ctx context.Context, tree string) (string, error) {
	h := sha256.New()
	head, err := git(ctx, tree, "log", "-1", "--no-show-signature", "--format=%H %ct")
	if err != nil {
		return "", fmt.Errorf("%s: git log: %w", tree, err)
	}
	commit, committed, ok := strings.Cut(head, " ")
	if _, err := strconv.ParseInt(committed, 10, 64); !ok || err != nil {
		return "", fmt.Errorf("%s: git log: unexpected output", tree)
	}
	fmt.Fprintf(h, "%s\x00", commit)
	status, err := git(ctx, tree, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return "", fmt.Errorf("%s: git status: %w", tree, err)
	}
	fmt.Fprintf(h, "%s\x00", status)
	out, err := git(ctx, tree, "diff", "--name-only", "-z", "HEAD")
	if err != nil {
		return "", fmt.Errorf("%s: git diff: %w", tree, err)
	}
	dirty := "c"
	if status != "" || out != "" {
		dirty = "d"
	}
	for _, name := range strings.Split(out, "\x00") {
		if name == "" {
			continue
		}
		info, err := statWithin(ctx, filepath.Join(tree, name))
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(h, "%s:missing\x00", name)
			continue
		}
		if err != nil {
			return "", gitFailure(GitFileMetadataUnavailable, 0, fmt.Errorf("tracked file metadata unavailable: %w", err))
		}
		fmt.Fprintf(h, "%s:%d:%d\x00", name, info.Size(), info.ModTime().UnixNano())
	}
	return committed + "." + dirty + "." + hex.EncodeToString(h.Sum(nil)[:16]), nil
}

func digestParts(digest string) (committed int64, dirty bool, ok bool) {
	parts := strings.Split(digest, ".")
	if len(parts) != 3 || (parts[1] != "c" && parts[1] != "d") || parts[2] == "" {
		return 0, false, false
	}
	committed, err := strconv.ParseInt(parts[0], 10, 64)
	return committed, parts[1] == "d", err == nil
}

type parsed struct {
	missing int
	newest  int64
	digests map[string]string
}

func (p parsed) newestCommit() int64 {
	newest := p.newest
	for _, digest := range p.digests {
		if committed, _, ok := digestParts(digest); ok && committed > newest {
			newest = committed
		}
	}
	return newest
}

func parseFingerprint(fp string) (parsed, bool) {
	parts := strings.Split(fp, "|")
	if len(parts) < 2 || parts[0] != fingerprintPrefix || !strings.HasPrefix(parts[1], "m=") {
		return parsed{}, false
	}
	p := parsed{digests: map[string]string{}}
	var err error
	if p.missing, err = strconv.Atoi(strings.TrimPrefix(parts[1], "m=")); err != nil || p.missing < 0 {
		return parsed{}, false
	}
	for _, part := range parts[2:] {
		key, value, found := strings.Cut(part, "=")
		if !found || key == "" || value == "" {
			return parsed{}, false
		}
		if key == "n" {
			if p.newest, err = strconv.ParseInt(value, 10, 64); err != nil {
				return parsed{}, false
			}
			continue
		}
		p.digests[key] = value
	}
	return p, true
}

func (p parsed) String() string {
	keys := make([]string, 0, len(p.digests))
	for k := range p.digests {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	fmt.Fprintf(&b, "%s|m=%d", fingerprintPrefix, p.missing)
	if p.newest > 0 {
		fmt.Fprintf(&b, "|n=%d", p.newest)
	}
	for _, k := range keys {
		fmt.Fprintf(&b, "|%s=%s", k, p.digests[k])
	}
	return b.String()
}

func Remember(previous, current string) string {
	was, wasOK := parseFingerprint(previous)
	is, isOK := parseFingerprint(current)
	if !wasOK || !isOK {
		return current
	}
	if newest := was.newestCommit(); newest > is.newest {
		is.newest = newest
	}
	return is.String()
}

func SameProgress(previous, current string) bool {
	was, wasOK := parseFingerprint(previous)
	is, isOK := parseFingerprint(current)
	if !wasOK && !isOK {
		return previous == current
	}
	if wasOK != isOK {
		return true
	}
	newest := was.newestCommit()
	for key, digest := range is.digests {
		before, shared := was.digests[key]
		if shared {
			if before != digest {
				return false
			}
			continue
		}
		if committed, dirty, ok := digestParts(digest); ok && len(was.digests) > 0 && (dirty || committed > newest) {
			return false
		}
	}
	return true
}

func MissingWorktrees(fingerprint string) int {
	p, _ := parseFingerprint(fingerprint)
	return p.missing
}

func Worktrees(ctx context.Context, repo string) ([]string, error) {
	listed, err := listWorktrees(ctx, repo)
	if err != nil {
		return nil, err
	}
	trees := make([]string, 0, len(listed))
	for _, t := range listed {
		code, missing, serr := treeProblem(ctx, t)
		if missing {
			continue
		}
		if err == nil && serr != nil {
			err = gitFailure(GitWorktreeUnreadable, t.place, serr)
		} else if err == nil && code != "" {
			err = gitFailure(code, t.place, errors.New("registered worktree cannot be read"))
		}
		trees = append(trees, t.path)
	}
	return trees, err
}

func treeProblem(ctx context.Context, tree listedTree) (code string, missing bool, err error) {
	_, err = statWithin(ctx, tree.path)
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
		return "", false, err
	case errors.Is(err, os.ErrNotExist) && tree.place > 1 && !tree.locked:
		return "", true, nil
	case err != nil:
		return GitWorktreeUnreadable, false, nil
	case tree.place == 1:
		return "", false, nil
	}
	_, err = statWithin(ctx, filepath.Join(tree.path, ".git"))
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
		return "", false, err
	case errors.Is(err, os.ErrNotExist):
		return GitWorktreePrunablePresent, false, nil
	case err != nil:
		return GitWorktreeUnreadable, false, nil
	}
	return "", false, nil
}

type listedTree struct {
	path                     string
	place                    int
	locked                   bool
	repository, repositories int
	key                      string
}

func (t listedTree) unread(code string) UnreadTree {
	return UnreadTree{Key: t.key, Path: t.path, Repository: t.repository, Repositories: t.repositories, Worktree: t.place, Code: code}
}

var listTrees = listWorktrees

func listWorktrees(ctx context.Context, repo string) ([]listedTree, error) {
	common, err := git(ctx, repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || common == "" {
		if err == nil {
			err = errors.New("git reported no common directory")
		}
		return nil, gitFailure(GitRepositoryUnreadable, 0, err)
	}
	var trees []listedTree
	if filepath.Base(common) == ".git" {
		trees = append(trees, listedTree{path: filepath.Dir(common), place: 1})
	}
	admin := filepath.Join(common, "worktrees")
	entries, err := os.ReadDir(admin)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, gitFailure(GitRepositoryUnreadable, 0, err)
	}
	var linked []listedTree
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(admin, entry.Name())
		b, err := os.ReadFile(filepath.Join(dir, "gitdir"))
		if err != nil {
			continue
		}
		dotGit := strings.TrimSpace(string(b))
		if dotGit == "" {
			continue
		}
		if !filepath.IsAbs(dotGit) {
			dotGit = filepath.Join(dir, dotGit)
		}
		_, lockErr := os.Stat(filepath.Join(dir, "locked"))
		linked = append(linked, listedTree{path: filepath.Dir(filepath.Clean(dotGit)), locked: lockErr == nil})
	}
	sort.Slice(linked, func(a, b int) bool { return linked[a].path < linked[b].path })
	for _, tree := range linked {
		tree.place = len(trees) + 1
		if filepath.Base(common) != ".git" {
			tree.place++
		}
		trees = append(trees, tree)
	}
	return trees, nil
}

var osStat = os.Stat

var errStatStuck = fmt.Errorf("an earlier look at this path has not returned: %w", context.DeadlineExceeded)

const maxStuckStats = 16

var stuckStats = struct {
	sync.Mutex
	paths map[string]bool
}{paths: map[string]bool{}}

func StuckStats() int {
	stuckStats.Lock()
	defer stuckStats.Unlock()
	return len(stuckStats.paths)
}

func statWithin(ctx context.Context, path string) (os.FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stuckStats.Lock()
	if stuckStats.paths[path] || len(stuckStats.paths) >= maxStuckStats {
		stuckStats.Unlock()
		return nil, errStatStuck
	}
	stuckStats.Unlock()
	type result struct {
		info os.FileInfo
		err  error
	}
	var mu sync.Mutex
	abandoned := false
	done := make(chan result, 1)
	go func() {
		info, err := osStat(path)
		mu.Lock()
		defer mu.Unlock()
		if abandoned {
			stuckStats.Lock()
			delete(stuckStats.paths, path)
			stuckStats.Unlock()
			return
		}
		done <- result{info, err}
	}()
	select {
	case r := <-done:
		return r.info, r.err
	case <-ctx.Done():
		mu.Lock()
		defer mu.Unlock()
		select {
		case r := <-done:
			return r.info, r.err
		default:
		}
		abandoned = true
		stuckStats.Lock()
		stuckStats.paths[path] = true
		stuckStats.Unlock()
		return nil, ctx.Err()
	}
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(envvar.WithoutSupervisorSession(os.Environ()), "GIT_OPTIONAL_LOCKS=0")
	cmd.WaitDelay = gitWaitDelay
	gitProcessGroup(cmd)
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", err
	}
	return strings.TrimRight(string(out), "\n"), nil
}
