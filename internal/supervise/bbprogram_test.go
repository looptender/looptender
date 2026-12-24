package supervise

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testpath"
)

func TestRecordBBProgramWritesOnlyAChange(t *testing.T) {
	dir := t.TempDir()
	program := testpath.Abs("/example/bin/bb")
	recordBBProgram(dir, program, "/example/bin:/usr/bin")
	path := filepath.Join(dir, state.BBProgramFileName)
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	recordBBProgram(dir, program, "/example/bin:/usr/bin")
	if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(old) {
		t.Fatalf("an unchanged record was written again: %v %v", info, err)
	}
	recordBBProgram(dir, program, "/example/other:/usr/bin")
	if rec, err := state.LoadBBProgram(dir); err != nil || rec == nil || rec.SearchPath != "/example/other:/usr/bin" {
		t.Fatalf("a changed PATH was not recorded: %+v %v", rec, err)
	}
}
