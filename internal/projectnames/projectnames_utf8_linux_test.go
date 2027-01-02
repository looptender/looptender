package projectnames

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSetNeverReportsSuccessForANameItCannotReturn(t *testing.T) {
	store := filepath.Join(t.TempDir(), "store")
	project := filepath.Join(t.TempDir(), "caf\xe9")
	if err := os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Set(store, project, "Cafe", time.Unix(1, 0)); err != nil {
		return
	}
	e, ok, err := Get(store, project)
	if err != nil || !ok || e.Name != "Cafe" {
		t.Fatalf("Set succeeded but Get = %+v, %v, %v", e, ok, err)
	}
}
