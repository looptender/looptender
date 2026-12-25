package snapshot

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestMissingNeedsAFolderThatCouldHoldTheFile(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	notFound := &fs.PathError{Op: "lstat", Path: "example", Err: fs.ErrNotExist}
	for name, tc := range map[string]struct {
		path string
		err  error
		want bool
	}{
		"a folder without the file":        {filepath.Join(root, "record.json"), notFound, true},
		"a missing folder":                 {filepath.Join(root, "absent", "record.json"), notFound, true},
		"two missing folders":              {filepath.Join(root, "absent", "below", "record.json"), notFound, true},
		"a plain file as the folder":       {filepath.Join(file, "record.json"), notFound, false},
		"a missing folder below that file": {filepath.Join(file, "below", "record.json"), notFound, false},
		"an unreadable record":             {filepath.Join(root, "record.json"), errors.New("fictional read failure"), false},
		"a record that is there":           {file, nil, false},
	} {
		if got := Missing(tc.path, tc.err); got != tc.want {
			t.Errorf("%s: missing = %v, want %v", name, got, tc.want)
		}
		if tc.err == notFound {
			_, err := LstatRecord(tc.path)
			if got := Missing(tc.path, err); got != tc.want {
				t.Errorf("%s, read from the disk: missing = %v, want %v (%v)", name, got, tc.want, err)
			}
		}
	}
}
