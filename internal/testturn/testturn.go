package testturn

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
)

const Limit = 30 * time.Second

func EndAtCleanup(t testing.TB, root string) {
	t.Helper()
	since := time.Now()
	t.Cleanup(func() {
		if err := End(root, since, Limit); err != nil {
			t.Errorf("after the test: %v", err)
		}
	})
}

func End(root string, since time.Time, limit time.Duration) error {
	turns, err := startedSince(root, since)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(limit)
	for _, turn := range turns {
		for {
			st, err := runner.Dir(turn).Status()
			running := err != nil || st.Phase == runner.Running
			if !running && !runner.WrapperAliveForTest(st.Record) {
				break
			}
			if time.Now().After(deadline) {
				name, _ := filepath.Rel(root, turn)
				return fmt.Errorf("the headless turn in %s and its runner did not end in %s: phase %q, process %d, %v", filepath.ToSlash(name), limit, st.Phase, st.Record.PID, err)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	return nil
}

func startedSince(root string, since time.Time) ([]string, error) {
	var turns []string
	now := time.Now()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.IsDir() || d.Name() != "run.json" {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		var rec runner.Record
		if json.Unmarshal(b, &rec) == nil && !rec.StartedAt.Before(since) && !rec.StartedAt.After(now) {
			turns = append(turns, filepath.Dir(path))
		}
		return nil
	})
	return turns, err
}
