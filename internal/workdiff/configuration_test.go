package workdiff

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/gittest"
)

func TestReadIgnoresRepositoryConfiguration(t *testing.T) {
	c := gittest.RepositoryWithItsOwnConfiguration(t)
	res, err := Read(context.Background(), c.Repo, Options{AllowedRoot: filepath.Dir(c.Repo), BaseRef: c.First})
	if err != nil {
		t.Fatal(err)
	}
	c.RequireUnused(t)
	if res.Dirty || !strings.Contains(res.Diff, "+Subproject commit ") {
		t.Fatalf("dirty %t, diff %q", res.Dirty, res.Diff)
	}
}
