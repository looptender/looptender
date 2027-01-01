package state

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"
)

const (
	patternPipeAfter        = time.Second
	maxStuckPatternSearches = 8
)

var patternSearches = struct {
	sync.Mutex
	running map[*patternSearch]bool
}{running: map[*patternSearch]bool{}}

type patternSearch struct {
	ctx  context.Context
	tree string
}

type PatternPipe struct {
	Name string
}

func (p *PatternPipe) Error() string {
	return fmt.Sprintf("%q in it is a named pipe, which Git would wait on", p.Name)
}

func untilPatternPipe(ctx context.Context, tree string, names ...string) (context.Context, context.CancelFunc) {
	ctx, stop := context.WithCancelCause(ctx)
	go stopAtPatternPipe(ctx, tree, names, stop)
	return ctx, func() { stop(nil) }
}

func patternPipeIn(ctx context.Context) *PatternPipe {
	var pipe *PatternPipe
	errors.As(context.Cause(ctx), &pipe)
	return pipe
}

func startPatternSearch(ctx context.Context, tree string) (func(), bool) {
	patternSearches.Lock()
	defer patternSearches.Unlock()
	stuckSearches := 0
	for s := range patternSearches.running {
		if s.ctx.Err() == nil {
			continue
		}
		if stuckSearches++; s.tree == tree || stuckSearches >= maxStuckPatternSearches {
			return nil, false
		}
	}
	s := &patternSearch{ctx: ctx, tree: tree}
	patternSearches.running[s] = true
	return func() {
		patternSearches.Lock()
		defer patternSearches.Unlock()
		delete(patternSearches.running, s)
	}, true
}

func stopAtPatternPipe(ctx context.Context, tree string, names []string, stop context.CancelCauseFunc) {
	if runtime.GOOS == "windows" {
		return
	}
	wait := time.NewTimer(patternPipeAfter)
	defer wait.Stop()
	select {
	case <-ctx.Done():
		return
	case <-wait.C:
	}
	ended, ok := startPatternSearch(ctx, tree)
	if !ok {
		return
	}
	defer ended()
	if found := findPatternPipe(ctx, tree, names); found != "" {
		stop(&PatternPipe{Name: found})
	}
}

func findPatternPipe(ctx context.Context, tree string, names []string) string {
	root, err := filepath.EvalSymlinks(tree)
	if err != nil {
		return ""
	}
	found := ""
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case ctx.Err() != nil:
			return filepath.SkipAll
		case err != nil:
			return nil
		case d.IsDir():
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil && path != root {
				return filepath.SkipDir
			}
		case d.Type()&fs.ModeNamedPipe != 0 && slices.Contains(names, d.Name()):
			if rel, err := filepath.Rel(root, path); err == nil {
				found = filepath.ToSlash(rel)
			}
			return filepath.SkipAll
		}
		return nil
	})
	return found
}
