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

func Fingerprint(repositories []string) (string, error) {
	return FingerprintContext(context.Background(), repositories)
}

func FingerprintContext(ctx context.Context, repositories []string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, FingerprintTimeout)
	defer cancel()
	missing := 0
	digests := map[string]string{}
	for i, repo := range repositories {
		placed := func(g *GitProgressError) error {
			g.Repository, g.Repositories = i+1, len(repositories)
			if g.Code == GitTimedOut && ctx.Err() != nil {
				g.Code = GitReadingUnfinished
			}
			return g
		}
		trees, gone, err := listWorktrees(ctx, repo)
		if err != nil {
			var g *GitProgressError
			if errors.As(err, &g) {
				return "", placed(g)
			}
			return "", placed(gitFailure(GitRepositoryUnreadable, 0, err))
		}
		missing += gone
		results := digestTrees(ctx, trees)
		for k, tree := range trees {
			if err := results[k].err; err != nil {
				var g *GitProgressError
				if errors.As(err, &g) {
					g.Worktree = tree.place
					return "", placed(g)
				}
				return "", placed(gitFailure(GitWorktreeCommandFailed, tree.place, err))
			}
			key := sha256.Sum256([]byte(tree.path))
			digests[hex.EncodeToString(key[:8])] = results[k].digest
		}
	}
	return parsed{missing: missing, digests: digests}.String(), nil
}

var fingerprintWorkers = 4

var readTreeDigest = treeDigest

type treeResult struct {
	digest string
	err    error
}

func digestTrees(ctx context.Context, trees []listedTree) []treeResult {
	results := make([]treeResult, len(trees))
	next := make(chan int)
	var wg sync.WaitGroup
	workers := fingerprintWorkers
	if workers < 1 {
		workers = 1
	}
	if workers > len(trees) {
		workers = len(trees)
	}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := range next {
				if err := ctx.Err(); err != nil {
					results[k].err = err
					continue
				}
				results[k].digest, results[k].err = readTreeDigest(ctx, trees[k].path)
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
	listed, _, err := listWorktrees(ctx, repo)
	trees := make([]string, 0, len(listed))
	for _, t := range listed {
		trees = append(trees, t.path)
	}
	return trees, err
}

type listedTree struct {
	path  string
	place int
}

func listWorktrees(ctx context.Context, repo string) (trees []listedTree, missing int, err error) {
	out, err := git(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, 0, gitFailure(GitRepositoryUnreadable, 0, err)
	}
	for i, entry := range strings.Split(out, "\n\n") {
		tree, prunable := "", false
		for _, line := range strings.Split(entry, "\n") {
			switch {
			case strings.HasPrefix(line, "worktree "):
				tree = strings.TrimPrefix(line, "worktree ")
			case line == "prunable" || strings.HasPrefix(line, "prunable "):
				prunable = true
			}
		}
		if tree == "" {
			continue
		}
		_, err := statWithin(ctx, tree)
		if prunable && i > 0 && errors.Is(err, os.ErrNotExist) {
			missing++
			continue
		}
		if prunable {
			return nil, 0, gitFailure(GitWorktreePrunablePresent, i+1, errors.New("registered worktree is marked prunable but its directory still exists"))
		}
		if err != nil {
			return nil, 0, gitFailure(GitWorktreeUnreadable, i+1, fmt.Errorf("registered worktree cannot be inspected and is not marked prunable: %w", err))
		}
		trees = append(trees, listedTree{path: tree, place: i + 1})
	}
	return trees, missing, nil
}

func statWithin(ctx context.Context, path string) (os.FileInfo, error) {
	type result struct {
		info os.FileInfo
		err  error
	}
	done := make(chan result, 1)
	go func() {
		info, err := os.Stat(path)
		done <- result{info, err}
	}()
	select {
	case r := <-done:
		return r.info, r.err
	case <-ctx.Done():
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
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", err
	}
	return strings.TrimRight(string(out), "\n"), nil
}
