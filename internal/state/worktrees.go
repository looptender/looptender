package state

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Worktree struct {
	Path     string
	Head     string
	Branch   string
	Detached bool
	Bare     bool
	Prunable bool
	Locked   bool
}

var commitID = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

func ListWorktrees(ctx context.Context, repo string) ([]Worktree, error) {
	out, err := git(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var list []Worktree
	for _, entry := range strings.Split(out, "\n\n") {
		var w Worktree
		for _, line := range strings.Split(entry, "\n") {
			switch {
			case strings.HasPrefix(line, "worktree "):
				w.Path = filepath.FromSlash(strings.TrimPrefix(line, "worktree "))
			case strings.HasPrefix(line, "HEAD "):
				w.Head = strings.TrimPrefix(line, "HEAD ")
			case strings.HasPrefix(line, "branch "):
				w.Branch = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
			case line == "detached":
				w.Detached = true
			case line == "bare":
				w.Bare = true
			case line == "prunable" || strings.HasPrefix(line, "prunable "):
				w.Prunable = true
			case line == "locked" || strings.HasPrefix(line, "locked "):
				w.Locked = true
			}
		}
		if w.Path == "" {
			continue
		}
		if w.Head != "" && !commitID.MatchString(w.Head) {
			return nil, errors.New("git reported an unrecognised commit ID")
		}
		list = append(list, w)
	}
	if len(list) == 0 {
		return nil, errors.New("git listed no worktrees")
	}
	return list, nil
}

func DirtyCount(ctx context.Context, tree string) (int, error) {
	return countStatus(ctx, tree, "--untracked-files=no", ".gitattributes")
}

func ChangedCount(ctx context.Context, tree string) (int, error) {
	return countStatus(ctx, tree, "--untracked-files=normal", ".gitattributes", ".gitignore")
}

func countStatus(ctx context.Context, tree, untracked string, patterns ...string) (int, error) {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	go stopAtPatternPipe(ctx, tree, patterns, stop)
	n, err := countChanges(ctx, tree, untracked)
	if pipe := (*PatternPipe)(nil); err != nil && errors.As(context.Cause(ctx), &pipe) {
		return 0, pipe
	}
	return n, err
}

func countChanges(ctx context.Context, tree, untracked string) (int, error) {
	view, err := openView(ctx, tree)
	if err != nil {
		return 0, err
	}
	defer view.Close()
	out, err := gitStatus(ctx, tree, view, untracked)
	if err != nil || out == "" {
		return 0, err
	}
	return len(strings.Split(out, "\n")), nil
}

type BaseRef struct {
	Name           string
	Commit         string
	RemoteTracking bool
	UpdatedAt      time.Time
}

var refName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`)

func ResolveBase(ctx context.Context, repo, name string) (BaseRef, error) {
	if name == "" {
		out, err := git(ctx, repo, "symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD")
		if err != nil || out == "" {
			return BaseRef{}, errors.New("the remote's default branch is not recorded; name a base")
		}
		name = out
	}
	if !refName.MatchString(name) || strings.Contains(name, "..") {
		return BaseRef{}, errors.New("unsupported base name")
	}
	commit, err := git(ctx, repo, "rev-parse", "--verify", "-q", name+"^{commit}")
	if err != nil || !commitID.MatchString(commit) {
		return BaseRef{}, errors.New("base does not resolve to a commit")
	}
	b := BaseRef{Name: name, Commit: commit}
	full, err := git(ctx, repo, "rev-parse", "--symbolic-full-name", name)
	if err == nil && strings.HasPrefix(full, "refs/") {
		b.RemoteTracking = strings.HasPrefix(full, "refs/remotes/")
		if out, err := git(ctx, repo, "reflog", "show", "-1", "--format=%ct", full, "--"); err == nil {
			if sec, err := strconv.ParseInt(out, 10, 64); err == nil {
				b.UpdatedAt = time.Unix(sec, 0).UTC()
			}
		}
	}
	return b, nil
}

func Ahead(ctx context.Context, repo, base, head string) (int, error) {
	if !commitID.MatchString(base) || !commitID.MatchString(head) {
		return 0, errors.New("unsupported commit ID")
	}
	out, err := git(ctx, repo, "rev-list", "--count", base+".."+head)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(out)
}
