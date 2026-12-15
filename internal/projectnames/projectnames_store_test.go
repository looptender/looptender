package projectnames

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheLockIsNeverFollowedOutOfTheStore(t *testing.T) {
	root := realDir(t)
	project := mkdir(t, filepath.Join(root, "example"))
	store := mkdir(t, filepath.Join(root, "store"))
	outside := mkdir(t, filepath.Join(root, "outside"))
	if err := os.Symlink(filepath.Join(outside, "example.lock"), filepath.Join(store, lockName+".lock")); err != nil {
		t.Fatal(err)
	}
	if err := Set(store, project, "Example", now); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a linked lock was used: %v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("the lock link was followed: %v", entries)
	}
	if _, err := os.Lstat(filepath.Join(store, FileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the record was written without the lock: %v", err)
	}
	if err := os.Remove(filepath.Join(store, lockName+".lock")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(store, lockName+".lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Set(store, project, "Example", now); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a folder was used as the lock: %v", err)
	}
}

func TestTheStoreIsRefusedInsideAGitCheckout(t *testing.T) {
	for name, gitAt := range map[string]string{
		"the state base is a checkout":   "",
		"the store folder is a checkout": filepath.Join("looptender", "projects"),
		"a folder between is a checkout": "looptender",
	} {
		t.Run(name, func(t *testing.T) {
			root := realDir(t)
			project := mkdir(t, filepath.Join(root, "example"))
			base := mkdir(t, filepath.Join(root, "state"))
			mkdir(t, filepath.Join(base, gitAt, ".git"))
			store := filepath.Join(base, "looptender", "projects")
			if err := Set(store, project, "Example", now); !errors.Is(err, ErrCheckout) {
				t.Fatalf("set: %v", err)
			}
			if _, _, err := Get(store, project); !errors.Is(err, ErrCheckout) {
				t.Fatalf("get: %v", err)
			}
			if _, err := Forget(store, project); !errors.Is(err, ErrCheckout) {
				t.Fatalf("forget: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(store, FileName)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a record was written in the checkout: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(store, lockName+".lock")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a lock was written in the checkout: %v", err)
			}
			if gitAt == "" {
				if _, err := os.Lstat(filepath.Join(base, "looptender")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("a folder was created in the checkout: %v", err)
				}
			}
		})
	}
}

func TestAWritePastTheReadLimitIsRefusedAndTheStoreStaysReadable(t *testing.T) {
	root := realDir(t)
	wide := mkdir(t, filepath.Join(root, strings.Repeat("&", 190)))
	store := mkdir(t, filepath.Join(root, "store"))
	var kept []string
	for i := 0; ; i++ {
		if i > MaxEntries {
			t.Fatal("the record never reached the read limit")
		}
		project := mkdir(t, filepath.Join(wide, fmt.Sprintf("%03d", i)))
		err := Set(store, project, "Example", now)
		if errors.Is(err, ErrFull) {
			if _, ok, gerr := Get(store, project); ok || gerr != nil {
				t.Fatalf("the refused name was kept: %v %v", ok, gerr)
			}
			break
		}
		if err != nil {
			t.Fatalf("set %d: %v", i, err)
		}
		kept = append(kept, project)
	}
	info, err := os.Stat(filepath.Join(store, FileName))
	if err != nil || info.Size() > maxBytes {
		t.Fatalf("record size: %v %v", info, err)
	}
	for _, p := range kept {
		if _, ok, err := Get(store, p); !ok || err != nil {
			t.Fatalf("a kept name became unreadable: %s %v %v", p, ok, err)
		}
	}
	if removed, err := Forget(store, kept[0]); !removed || err != nil {
		t.Fatalf("forget after a refusal: %v %v", removed, err)
	}
}
