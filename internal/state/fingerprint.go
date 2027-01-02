package state

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/gitexec"
	"github.com/looptender/looptender/internal/snapshot"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	Pipe         string `json:"pipe,omitempty"`
}

func (u UnreadTree) Problem() *GitProgressError {
	return &GitProgressError{Code: u.Code, Repository: u.Repository, Repositories: u.Repositories, Worktree: u.Worktree}
}

type ProgressRead struct {
	Fingerprint string
	Unread      []UnreadTree
	NextStart   string
	Lists       map[string]RecordedList
	FromRecord  []int
	Repos       int
}

type ReadPlan struct {
	LeaveOut map[string]bool
	StartAt  string
	Lists    map[string]RecordedList
	Except   func(path string) bool
	ExceptIn string
}

var identityStat = snapshot.Stat

type exceptScope struct {
	except  func(string) bool
	path    string
	turn    chan struct{}
	known   bool
	parents []os.FileInfo
}

func newExceptScope(plan ReadPlan) *exceptScope {
	if plan.Except == nil {
		return nil
	}
	return &exceptScope{except: plan.Except, path: plan.ExceptIn, turn: make(chan struct{}, 1)}
}

func (s *exceptScope) holds(ctx context.Context, tree string) (bool, error) {
	if s.path == "" {
		return true, nil
	}
	select {
	case s.turn <- struct{}{}:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	defer func() { <-s.turn }()
	if !s.known {
		var parents []os.FileInfo
		for dir := filepath.Dir(s.path); ; dir = filepath.Dir(dir) {
			info, err := identityWithin(ctx, dir)
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				return false, err
			}
			if err == nil {
				parents = append(parents, info)
			}
			if dir == filepath.Dir(dir) {
				break
			}
		}
		s.parents, s.known = parents, true
	}
	top, err := identityWithin(ctx, tree)
	if err != nil {
		return false, err
	}
	for _, parent := range s.parents {
		if os.SameFile(top, parent) {
			return true, nil
		}
	}
	return false, nil
}

type exceptKey struct{}

func exceptOf(ctx context.Context) func(string) bool {
	except, _ := ctx.Value(exceptKey{}).(func(string) bool)
	return except
}

type RecordedTree struct {
	Path     string `json:"path"`
	Place    int    `json:"place"`
	Prunable bool   `json:"prunable,omitempty"`
}

type RecordedList struct {
	Trees    []RecordedTree `json:"trees"`
	Timeouts int            `json:"timeouts,omitempty"`
	LeaveOut int            `json:"leaveOut,omitempty"`
}

const (
	maxRecordedTrees = 1000
	maxRecordedPath  = 4096
)

func recordList(listed []listedTree) (RecordedList, bool) {
	if len(listed) > maxRecordedTrees {
		return RecordedList{}, false
	}
	r := RecordedList{Trees: []RecordedTree{}}
	for _, t := range listed {
		if len(t.path) > maxRecordedPath {
			return RecordedList{}, false
		}
		r.Trees = append(r.Trees, RecordedTree{Path: t.path, Place: t.place, Prunable: t.prunable})
	}
	return r, true
}

func (r RecordedList) listed() []listedTree {
	out := make([]listedTree, 0, len(r.Trees))
	for _, t := range r.Trees {
		out = append(out, listedTree{path: t.Path, place: t.Place, prunable: t.Prunable, recorded: true})
	}
	return out
}

func listBackoff(timeouts int) int {
	return min(1<<min(max(timeouts, 1)-1, 3)-1, maxLeaveOut)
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
	scope := newExceptScope(plan)
	read := ProgressRead{Lists: map[string]RecordedList{}, Repos: len(repos)}
	var unread []UnreadTree
	var trees []listedTree
	type listing struct {
		listed     []listedTree
		fromRecord bool
		list       *RecordedList
		err        error
	}
	listings := make([]listing, len(repos))
	phase, endPhase := context.WithTimeout(ctx, listPhase)
	slots := make(chan struct{}, listWorkers)
	var wg sync.WaitGroup
	for i, repo := range repos {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			l := &listings[i]
			l.listed, l.fromRecord, l.list, l.err = listRepository(phase, repo, plan.Lists[filepath.Clean(repo)])
		}()
	}
	wg.Wait()
	endPhase()
	var failed error
	for i, repo := range repos {
		l := listings[i]
		if l.list != nil {
			read.Lists[filepath.Clean(repo)] = *l.list
		}
		if l.err != nil {
			if failed == nil {
				var g *GitProgressError
				if !errors.As(l.err, &g) {
					g = gitFailure(GitRepositoryUnreadable, 0, l.err)
				}
				g.Repository, g.Repositories = i+1, len(repos)
				failed = g
			}
			continue
		}
		if l.fromRecord {
			read.FromRecord = append(read.FromRecord, i+1)
		}
		for _, tree := range l.listed {
			if tree.bare {
				continue
			}
			tree.repository, tree.repositories, tree.key = i+1, len(repos), treeKey(tree.path)
			tree.scope = scope
			if plan.LeaveOut[tree.key] {
				unread = append(unread, tree.unread(GitBackedOff))
				continue
			}
			trees = append(trees, tree)
		}
	}
	if failed != nil {
		return ProgressRead{Lists: read.Lists, Repos: len(repos)}, failed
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
			u := tree.unread(r.code)
			u.Pipe = r.pipe
			unread = append(unread, u)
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
	read.Fingerprint, read.Unread, read.NextStart = parsed{missing: missing, digests: digests}.String(), unread, next
	return read, nil
}

var (
	listTimeout = 10 * time.Second
	listPhase   = 15 * time.Second
)

const listWorkers = 8

func listRepository(ctx context.Context, repo string, recorded RecordedList) ([]listedTree, bool, *RecordedList, error) {
	if recorded.LeaveOut > 0 && len(recorded.Trees) > 0 {
		recorded.LeaveOut--
		return recorded.listed(), true, &recorded, nil
	}
	lctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	listed, err := listTrees(lctx, repo)
	if err == nil {
		if list, ok := recordList(listed); ok {
			return listed, false, &list, nil
		}
		return listed, false, nil, nil
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		return nil, false, nil, err
	}
	if len(recorded.Trees) == 0 {
		return nil, false, nil, &GitProgressError{Code: GitListingTimedOut, err: err}
	}
	recorded.Timeouts++
	recorded.LeaveOut = listBackoff(recorded.Timeouts)
	return recorded.listed(), true, &recorded, nil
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
	pipe    string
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
	sctx, stop := untilPatternPipe(tctx, tree.path, ".gitattributes")
	defer stop()
	if tree.scope != nil {
		holds, err := tree.scope.holds(tctx, tree.path)
		if code, ok := stopped(err); ok {
			return treeResult{code: code}
		}
		if holds {
			sctx = context.WithValue(sctx, exceptKey{}, tree.scope.except)
		}
	}
	digest, err := readTreeDigest(sctx, tree.path)
	if err == nil {
		return treeResult{digest: digest}
	}
	if pipe := patternPipeIn(sctx); pipe != nil {
		return treeResult{code: GitAttributesPipe, pipe: pipe.Name}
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

func exceptPathspec(ctx context.Context, tree string, view *gitexec.View) ([]string, error) {
	except := exceptOf(ctx)
	if except == nil {
		return nil, nil
	}
	status, err := gitStatus(ctx, tree, view, "--untracked-files=no", "-z")
	if err != nil {
		return nil, fmt.Errorf("%s: git status: %w", tree, err)
	}
	changed, err := gitView(ctx, tree, view, "diff", "--ignore-submodules=all", "--no-renames", "--no-ext-diff", "--no-textconv", "--name-only", "-z", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("%s: git diff: %w", tree, err)
	}
	seen := map[string]bool{}
	var matched []string
	consider := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		if except(filepath.Join(tree, filepath.FromSlash(name))) {
			matched = append(matched, name)
		}
	}
	for _, entry := range strings.Split(status, "\x00") {
		if len(entry) > 3 {
			consider(entry[3:])
		}
	}
	for _, name := range strings.Split(changed, "\x00") {
		consider(name)
	}
	if len(matched) != 1 {
		return nil, nil
	}
	return []string{"--", ":(top)", ":(top,exclude,literal)" + matched[0]}, nil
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
	view, err := openView(ctx, tree)
	if err != nil {
		return "", fmt.Errorf("%s: git folder: %w", tree, err)
	}
	defer view.Close()
	spec, err := exceptPathspec(ctx, tree, view)
	if err != nil {
		return "", err
	}
	status, err := gitStatus(ctx, tree, view, append([]string{"--untracked-files=no"}, spec...)...)
	if err != nil {
		return "", fmt.Errorf("%s: git status: %w", tree, err)
	}
	fmt.Fprintf(h, "%s\x00", status)
	out, err := gitView(ctx, tree, view, append([]string{"diff", "--ignore-submodules=all", "--no-renames", "--no-ext-diff", "--no-textconv", "--name-only", "-z", "HEAD"}, spec...)...)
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
		info, err := statWithin(ctx, tree, filepath.Join(tree, name))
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

func openView(ctx context.Context, tree string) (*gitexec.View, error) {
	return gitexec.OpenView(ctx, tree, func(v *gitexec.View, args ...string) (string, error) {
		if v != nil {
			return gitView(ctx, tree, v, args...)
		}
		return git(ctx, tree, args...)
	})
}

func gitStatus(ctx context.Context, tree string, view *gitexec.View, rest ...string) (string, error) {
	return gitView(ctx, tree, view, append([]string{"status", "--porcelain", "--ignore-submodules=all", "--no-renames"}, rest...)...)
}

func gitView(ctx context.Context, tree string, view *gitexec.View, args ...string) (string, error) {
	return runGit(ctx, tree, func(ctx context.Context, env []string) *exec.Cmd { return view.Command(ctx, env, args...) })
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
	_, err = statWithin(ctx, filepath.Dir(tree.path), tree.path)
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
		return "", false, err
	case (tree.prunable || tree.recorded) && tree.place > 1 && errors.Is(err, os.ErrNotExist):
		return "", true, nil
	case tree.prunable:
		return GitWorktreePrunablePresent, false, nil
	case err != nil:
		return GitWorktreeUnreadable, false, nil
	}
	return "", false, nil
}

type listedTree struct {
	path                     string
	place                    int
	prunable, bare, recorded bool
	repository, repositories int
	key                      string
	scope                    *exceptScope
}

func (t listedTree) unread(code string) UnreadTree {
	return UnreadTree{Key: t.key, Path: t.path, Repository: t.repository, Repositories: t.repositories, Worktree: t.place, Code: code}
}

var listTrees = listWorktrees

func listWorktrees(ctx context.Context, repo string) ([]listedTree, error) {
	out, err := git(ctx, repo, "worktree", "list", "--porcelain", "-z")
	sep, end := "\x00", "\x00\x00"
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 129 && ctx.Err() == nil {
		out, err = git(ctx, repo, "worktree", "list", "--porcelain")
		sep, end = "\n", "\n\n"
	}
	if err != nil {
		return nil, gitFailure(GitRepositoryUnreadable, 0, err)
	}
	var trees []listedTree
	for i, entry := range strings.Split(strings.TrimRight(out, sep), end) {
		tree := listedTree{place: i + 1}
		for _, line := range strings.Split(entry, sep) {
			switch {
			case strings.HasPrefix(line, "worktree "):
				tree.path = strings.TrimPrefix(line, "worktree ")
			case line == "bare":
				tree.bare = true
			case line == "prunable" || strings.HasPrefix(line, "prunable "):
				tree.prunable = true
			}
		}
		if tree.path != "" {
			trees = append(trees, tree)
		}
	}
	return trees, nil
}

var osStat = os.Stat

var errStatStuck = fmt.Errorf("an earlier look at this path has not returned: %w", context.DeadlineExceeded)

const maxStuckPerParent = 16

var stuck = struct {
	sync.Mutex
	inFlight  map[string]int
	abandoned map[string]int
}{inFlight: map[string]int{}, abandoned: map[string]int{}}

func StuckStats() int {
	stuck.Lock()
	defer stuck.Unlock()
	n := 0
	for _, c := range stuck.abandoned {
		n += c
	}
	return n
}

func statWithin(ctx context.Context, parent, path string) (os.FileInfo, error) {
	var got atomic.Pointer[os.FileInfo]
	err := lookWithin(ctx, parent, path, func(path string) error {
		info, err := osStat(path)
		if err == nil {
			got.Store(&info)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return *got.Load(), nil
}

func identityWithin(ctx context.Context, path string) (os.FileInfo, error) {
	var got atomic.Pointer[os.FileInfo]
	err := lookWithin(ctx, filepath.Dir(path), path, func(path string) error {
		info, err := identityStat(path)
		if err == nil {
			got.Store(&info)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return *got.Load(), nil
}

func lookWithin(ctx context.Context, parent, path string, look func(string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	stuck.Lock()
	if stuck.abandoned[path] > 0 || stuck.inFlight[parent] >= maxStuckPerParent {
		stuck.Unlock()
		return errStatStuck
	}
	stuck.inFlight[parent]++
	stuck.Unlock()
	var mu sync.Mutex
	abandoned := false
	done := make(chan error, 1)
	go func() {
		err := look(path)
		mu.Lock()
		defer mu.Unlock()
		stuck.Lock()
		if stuck.inFlight[parent]--; stuck.inFlight[parent] <= 0 {
			delete(stuck.inFlight, parent)
		}
		if abandoned {
			if stuck.abandoned[path]--; stuck.abandoned[path] <= 0 {
				delete(stuck.abandoned, path)
			}
		}
		stuck.Unlock()
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		mu.Lock()
		defer mu.Unlock()
		select {
		case err := <-done:
			return err
		default:
		}
		abandoned = true
		stuck.Lock()
		stuck.abandoned[path]++
		stuck.Unlock()
		return ctx.Err()
	}
}

const maxGitOutput = 16 << 20

type cappedOutput struct {
	bytes.Buffer
	cancel context.CancelFunc
	over   bool
}

var errGitOutput = errors.New("git wrote more output than a check reads")

func (c *cappedOutput) Write(p []byte) (int, error) {
	if c.Len()+len(p) > maxGitOutput {
		c.over = true
		c.cancel()
		return 0, errGitOutput
	}
	return c.Buffer.Write(p)
}

var (
	startGit = (*exec.Cmd).Start
	waitGit  = (*exec.Cmd).Wait
	gitGrace = gitWaitDelay + time.Second
)

const maxAbandonedGit = 8

var errGitStuck = fmt.Errorf("an earlier git in this directory has not exited: %w", context.DeadlineExceeded)

var abandonedGit = struct {
	sync.Mutex
	dirs  map[string]int
	total int
}{dirs: map[string]int{}}

func AbandonedGits() int {
	abandonedGit.Lock()
	defer abandonedGit.Unlock()
	return abandonedGit.total
}

func abandonGit(dir string, done <-chan error) {
	abandonedGit.Lock()
	abandonedGit.dirs[dir]++
	abandonedGit.total++
	abandonedGit.Unlock()
	go func() {
		<-done
		abandonedGit.Lock()
		if abandonedGit.dirs[dir]--; abandonedGit.dirs[dir] <= 0 {
			delete(abandonedGit.dirs, dir)
		}
		abandonedGit.total--
		abandonedGit.Unlock()
	}()
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	return runGit(ctx, dir, func(ctx context.Context, env []string) *exec.Cmd { return gitexec.Progress(ctx, env, args...) })
}

func runGit(ctx context.Context, dir string, command func(ctx context.Context, env []string) *exec.Cmd) (string, error) {
	abandonedGit.Lock()
	refused := abandonedGit.dirs[dir] > 0 || abandonedGit.total >= maxAbandonedGit
	abandonedGit.Unlock()
	if refused {
		return "", errGitStuck
	}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := command(ctx, envvar.WithoutSupervisorSession(os.Environ()))
	cmd.Dir = dir
	cmd.WaitDelay = gitWaitDelay
	gitProcessGroup(cmd)
	out := &cappedOutput{cancel: cancel}
	cmd.Stdout = out
	start, wait, graceFor := startGit, waitGit, gitGrace
	if err := start(cmd); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- wait(cmd) }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		grace := time.NewTimer(graceFor)
		select {
		case err = <-done:
			grace.Stop()
		case <-grace.C:
			abandonGit(dir, done)
			return "", ctx.Err()
		}
	}
	if out.over {
		return "", errGitOutput
	}
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", err
	}
	return strings.TrimRight(out.String(), "\n"), nil
}
