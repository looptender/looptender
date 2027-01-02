//go:build unix

package textfile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type appendingWriter struct {
	t    *testing.T
	path string
}

func (w appendingWriter) Write(b []byte) (int, error) {
	f, err := os.OpenFile(w.path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		w.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("more"); err != nil {
		w.t.Fatal(err)
	}
	return len(b), nil
}

func TestCopyRegularNoFollowReportsGrowth(t *testing.T) {
	for _, limit := range []int64{8, 64} {
		path := filepath.Join(t.TempDir(), "fictional")
		if err := os.WriteFile(path, []byte("12345678"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := CopyRegularNoFollow(appendingWriter{t, path}, path, limit); !errors.Is(err, ErrChanged) {
			t.Errorf("limit %d: %v", limit, err)
		}
	}
}
