package health

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/probe"
)

func TestNullCandidateEntryDoesNotCrash(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(`{"candidates":{"backup":null}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 3, 9, 12, 0, 0, 0, time.UTC)
	if r.Healthy("backup", now, time.Hour) {
		t.Error("an empty entry is healthy")
	}
	r.Record("backup", probe.Result{At: now, OK: true})
	if !r.Healthy("backup", now, time.Hour) {
		t.Error("the recorded result was not kept")
	}
}
