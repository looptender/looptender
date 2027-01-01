//go:build unix

package state

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestAPatternFileThatIsNotARegularFileDoesNotStallTheRead(t *testing.T) {
	for name, place := range map[string]func(repo, personal string) (path, key string){
		"attributes setting": func(repo, _ string) (string, string) {
			return filepath.Join(repo, "example-pipe"), "core.attributesFile"
		},
		"excludes setting":     func(repo, _ string) (string, string) { return filepath.Join(repo, "example-pipe"), "core.excludesFile" },
		"attributes":           func(repo, _ string) (string, string) { return filepath.Join(repo, ".git", "info", "attributes"), "" },
		"excludes":             func(repo, _ string) (string, string) { return filepath.Join(repo, ".git", "info", "exclude"), "" },
		"personal attributes":  func(_, personal string) (string, string) { return filepath.Join(personal, "attributes"), "" },
		"personal ignore file": func(_, personal string) (string, string) { return filepath.Join(personal, "ignore"), "" },
	} {
		t.Run(name, func(t *testing.T) {
			repo, run := gitRepo(t)
			config := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", config)
			path, key := place(repo, filepath.Join(config, "git"))
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(path, 0o600); err != nil {
				t.Fatal(err)
			}
			if key != "" {
				run(repo, nil, "config", key, path)
			}
			if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("edited\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if n, err := DirtyCount(ctx, repo); err != nil || n != 1 {
				t.Fatalf("%d changes, %v; want 1", n, err)
			}
			if _, err := Fingerprint([]string{repo}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
