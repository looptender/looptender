package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/envvar"
)

func TestLoadReviewedUsesTheReviewedRoutesAndWritesNothing(t *testing.T) {
	root := t.TempDir()
	routes := filepath.Join(root, "routes.yaml")
	t.Setenv(envvar.RoutesFile.Name(), routes)
	t.Setenv(envvar.RoutesFile.Legacy(), "")
	path := filepath.Join(root, "looptender.yaml")
	body := "version: 1\nloop:\n  name: example-loop\n  state_dir: " + filepath.Join(root, "state") + "\n  routes: standard\n  prompt: Continue the fictional task.\n  adapter: codex\n  provider: codex\n  group: example-first\n  codex:\n    workdir: " + root + "\n    model: example-model\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	reviewed := "version: 1\nroutes:\n  - {id: example-added, provider: claude-code, model: example-added-model, group: example-second, enter: headless}\n"
	cfg, err := LoadReviewed(path, map[SourceKind][]byte{SourceStandardRoutes: []byte(reviewed)})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RouteList.Unreadable || cfg.FallbackSet == nil || len(cfg.FallbackSet.Candidates) != 1 || cfg.FallbackSet.Candidates[0].ID != "example-added" {
		t.Fatalf("reviewed routes = %+v %+v", cfg.RouteList, cfg.FallbackSet)
	}
	if _, err := os.Lstat(routes); !os.IsNotExist(err) {
		t.Fatalf("the route list was written: %v", err)
	}
	if saved, err := LoadReviewed(path, nil); err != nil || !saved.RouteList.Unreadable || saved.RouteList.Problem != "missing" {
		t.Fatalf("without reviewed routes the saved list is read: %+v %v", saved, err)
	}
}
