package state

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"
)

const patternPipeAfter = time.Second

type PatternPipe struct {
	Name string
}

func (p *PatternPipe) Error() string {
	return fmt.Sprintf("%q in it is a named pipe, which Git would wait on", p.Name)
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
	if found := findPatternPipe(ctx, tree, names); found != "" {
		stop(&PatternPipe{Name: found})
	}
}

func findPatternPipe(ctx context.Context, tree string, names []string) string {
	found := ""
	_ = filepath.WalkDir(tree, func(path string, d fs.DirEntry, err error) error {
		switch {
		case ctx.Err() != nil:
			return filepath.SkipAll
		case err != nil:
			return nil
		case d.IsDir():
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil && path != tree {
				return filepath.SkipDir
			}
		case d.Type()&fs.ModeNamedPipe != 0 && slices.Contains(names, d.Name()):
			if rel, err := filepath.Rel(tree, path); err == nil {
				found = filepath.ToSlash(rel)
			}
			return filepath.SkipAll
		}
		return nil
	})
	return found
}
