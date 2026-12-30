package workdiff

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/gittest"
)

func TestReadIgnoresRepositoryConfiguration(t *testing.T) {
	c := gittest.RepositoryWithItsOwnConfiguration(t)
	res, err := Read(context.Background(), c.Repo, Options{AllowedRoot: filepath.Dir(c.Repo), BaseRef: c.First, CommandTimeout: time.Minute, TotalTimeout: 2 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	c.RequireUnused(t)
	if res.Dirty || !strings.Contains(res.Diff, "+Subproject commit ") {
		t.Fatalf("dirty %t, diff %q", res.Dirty, res.Diff)
	}
}

func TestAFreshWorktreeWithAContentFilterHasNoDiff(t *testing.T) {
	f := gittest.FreshWorktreeWithAContentFilter(t)
	res, err := Read(context.Background(), f.Tree, Options{AllowedRoot: filepath.Dir(f.Tree), CommandTimeout: time.Minute, TotalTimeout: 2 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	f.RequireFilterUnused(t)
	if res.Dirty || len(res.Files) != 0 || res.Diff != "" {
		t.Fatalf("dirty %t, files %+v, diff %q", res.Dirty, res.Files, res.Diff)
	}
}

func TestASparseCheckoutShowsAnEditOutsideItsFolders(t *testing.T) {
	s := gittest.SparseCheckout(t, "folders", false)
	s.WriteOutside(t, "edited example\n")
	res, err := Read(context.Background(), s.Tree, Options{AllowedRoot: filepath.Dir(s.Tree), CommandTimeout: time.Minute, TotalTimeout: 2 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 1 || res.Files[0].Path != "outside/one.txt" {
		t.Fatalf("files %+v; want the edited one", res.Files)
	}
}
