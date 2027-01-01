package state

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/gittest"
)

func TestASparseCheckoutCountsWhatGitStatusCounts(t *testing.T) {
	for layout := range gittest.SparseLayouts {
		for _, linked := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, linked %t", layout, linked), func(t *testing.T) {
				s := gittest.SparseCheckout(t, layout, linked)
				counts := func(step string, tracked, all int) string {
					t.Helper()
					if n := strings.Count(s.Status(t), "\n"); n != all {
						t.Fatalf("%s: git status lists %d changes, want %d", step, n, all)
					}
					for range 2 {
						if n, err := DirtyCount(context.Background(), s.Tree); err != nil || n != tracked {
							t.Fatalf("%s: %d tracked changes, %v; want %d", step, n, err, tracked)
						}
						if n, err := ChangedCount(context.Background(), s.Tree); err != nil || n != all {
							t.Fatalf("%s: %d changes, %v; want %d", step, n, err, all)
						}
					}
					print, err := Fingerprint([]string{s.Tree})
					if err != nil {
						t.Fatal(err)
					}
					return print
				}
				untouched := counts("untouched", 0, 0)
				s.WriteOutside(t, "example\n")
				if !SameProgress(untouched, counts("present and unedited", 0, 0)) {
					t.Fatal("an unedited file outside the sparse folders was progress")
				}
				s.WriteOutside(t, "edited example\n")
				inside := filepath.Join(s.Tree, "inside", "one.txt")
				at := time.Now().Add(-time.Hour)
				if err := os.Chtimes(inside, at, at); err != nil {
					t.Fatal(err)
				}
				if SameProgress(untouched, counts("edited", 1, 1)) {
					t.Fatal("an edited file outside the sparse folders was not progress")
				}
				if err := os.Remove(s.Outside); err != nil {
					t.Fatal(err)
				}
				if !SameProgress(untouched, counts("absent again", 0, 0)) {
					t.Fatal("a file absent from a sparse checkout was progress")
				}
				if err := os.MkdirAll(filepath.Dir(s.Outside), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(filepath.Dir(s.Outside), "new.txt"), []byte("new\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				counts("untracked", 0, 1)
			})
		}
	}
}
