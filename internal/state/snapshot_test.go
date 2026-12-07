package state

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/snapshot"
)

func TestStateSnapshotSaveReplacesFileHeldByReader(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "café-项目")
	if err := Save(dir, File{LastState: "first"}); err != nil {
		t.Fatal(err)
	}
	held, err := snapshot.Open(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := Save(dir, File{LastState: "second"}); err != nil {
		t.Fatalf("save blocked by an open reader: %v", err)
	}
	if f, err := Load(dir); err != nil || f.LastState != "second" {
		t.Fatalf("replacement not visible: %+v %v", f, err)
	}
	old, err := io.ReadAll(held)
	if err != nil || !strings.Contains(string(old), `"lastState":"first"`) {
		t.Fatalf("held snapshot: %q %v", old, err)
	}
}
