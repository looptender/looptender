package nativelane

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestALaneNamedLikeTheFolderKeepsItsFiles(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, id := range []string{RequestsDirName, RefusedDirName} {
		t.Run(id, func(t *testing.T) {
			dir := t.TempDir()
			if err := update(dir, func(f *File) (bool, error) {
				f.Lanes = append(f.Lanes, Lane{ID: id, Loop: "example-loop", Route: "primary", Backend: "headless", Branch: "lt/example", SpawnedAt: now, State: Settled})
				return true, nil
			}); err != nil {
				t.Fatal(err)
			}
			keep := filepath.Join(LaneDir(dir, id), "example.json")
			if err := os.MkdirAll(filepath.Dir(keep), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(keep, []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			if out, err := RefusePending(dir, "example-loop", now, "lanes are off"); err != nil || len(out) != 0 {
				t.Fatalf("%+v %v", out, err)
			}
			if out, err := StartRequested(context.Background(), dir, "example-loop", nil, StartDeps{Deps: Deps{Now: func() time.Time { return now }}}); err != nil || len(out) != 0 {
				t.Fatalf("%+v %v", out, err)
			}
			if _, err := os.Stat(keep); err != nil {
				t.Fatal("a lane's file was removed", err)
			}
			if _, err := PrepareRequestFolder(dir); !errors.Is(err, ErrFolderReserved) {
				t.Fatalf("the folder was given: %v", err)
			}
		})
	}
}
