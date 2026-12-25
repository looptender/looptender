package config

import (
	"errors"
	"os"
	"runtime"
	"testing"
)

func wantDefault(t *testing.T, path string, err error) {
	t.Helper()
	got, gotErr := DefaultPath()
	if got != path || !errors.Is(gotErr, err) || (err == nil && gotErr != nil) {
		t.Fatalf("DefaultPath = %q %v, want %q %v", got, gotErr, path, err)
	}
}

func TestDefaultPath(t *testing.T) {
	t.Chdir(t.TempDir())
	wantDefault(t, FileName, nil)
	if err := os.WriteFile(LegacyFileName, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantDefault(t, LegacyFileName, nil)
	if err := os.WriteFile(FileName, []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantDefault(t, "", ErrDefaultAmbiguous)
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(FileName+"|"+LegacyFileName, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		wantDefault(t, "", ErrDefaultAmbiguous)
	}
	if err := os.Remove(LegacyFileName); err != nil {
		t.Fatal(err)
	}
	wantDefault(t, FileName, nil)
}

func TestDefaultPathWithLinks(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func() error
		want  string
		err   error
	}{
		{"keepgoing.yaml links to looptender.yaml", func() error {
			if err := os.WriteFile(FileName, nil, 0o600); err != nil {
				return err
			}
			return os.Symlink(FileName, LegacyFileName)
		}, FileName, nil},
		{"looptender.yaml links to keepgoing.yaml", func() error {
			if err := os.WriteFile(LegacyFileName, nil, 0o600); err != nil {
				return err
			}
			return os.Symlink(LegacyFileName, FileName)
		}, LegacyFileName, nil},
		{"a hard link", func() error {
			if err := os.WriteFile(LegacyFileName, nil, 0o600); err != nil {
				return err
			}
			return os.Link(LegacyFileName, FileName)
		}, FileName, nil},
		{"a link to nothing beside a file", func() error {
			if err := os.WriteFile(FileName, nil, 0o600); err != nil {
				return err
			}
			return os.Symlink("absent.yaml", LegacyFileName)
		}, "", ErrDefaultAmbiguous},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := tc.setup(); err != nil {
				t.Skipf("links are not available here: %v", err)
			}
			wantDefault(t, tc.want, tc.err)
		})
	}
}
