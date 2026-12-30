package snapshot

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestReadRegularReadsAFileAndRefusesAnythingElse(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("example"), 0o600); err != nil {
		t.Fatal(err)
	}
	if raw, err := ReadRegular(file); err != nil || string(raw) != "example" {
		t.Errorf("%q %v", raw, err)
	}
	if _, err := ReadRegular(filepath.Join(dir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Error(err)
	}
	if _, err := ReadRegular(dir); !errors.Is(err, ErrNotRegular) {
		t.Error(err)
	}
	if _, err := ReadRegular(os.DevNull); !errors.Is(err, ErrNotRegular) {
		t.Error(err)
	}
}
