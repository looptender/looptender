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
	if raw, err := ReadRegular(file, 64); err != nil || string(raw) != "example" {
		t.Errorf("%q %v", raw, err)
	}
	if _, err := ReadRegular(filepath.Join(dir, "missing"), 64); !errors.Is(err, os.ErrNotExist) {
		t.Error(err)
	}
	if _, err := ReadRegular(dir, 64); !errors.Is(err, ErrNotRegular) {
		t.Error(err)
	}
	if _, err := ReadRegular(os.DevNull, 64); !errors.Is(err, ErrNotRegular) {
		t.Error(err)
	}
}

func TestReadRegularRefusesAFileOverTheLimit(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("example"), 0o600); err != nil {
		t.Fatal(err)
	}
	if raw, err := ReadRegular(file, 7); err != nil || string(raw) != "example" {
		t.Errorf("%q %v", raw, err)
	}
	if raw, err := ReadRegular(file, 6); !errors.Is(err, ErrTooLarge) || raw != nil {
		t.Errorf("%q %v", raw, err)
	}
	if err := os.Truncate(file, 64<<30); err != nil {
		t.Skip(err)
	}
	if raw, err := ReadRegular(file, 4<<20); !errors.Is(err, ErrTooLarge) || raw != nil {
		t.Errorf("%d bytes, %v", len(raw), err)
	}
}
