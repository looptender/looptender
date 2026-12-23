//go:build darwin || linux

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/registry"
)

const (
	wantNoStoreNamed = "No memory store is named."
	wantNoSuchStore  = "No such memory store."
	wantStoreUnread  = "The memory store cannot be read."
	wantNoSuchLane   = "No such lane."
	wantLaneUnread   = "The lane record cannot be read."
	wantNoShared     = "No shared rules file."
	wantSharedUnread = "The shared rules file cannot be read safely."
)

type notThereFixture struct {
	root, registryDir string
	entries           []registry.Entry
}

func newNotThereFixture(t *testing.T) notThereFixture {
	t.Helper()
	isolateTestUserDir(t, t.TempDir())
	root := t.TempDir()
	x := notThereFixture{root: root, registryDir: dockScratch(t, root, dockNow)}
	f, err := registry.Load(x.registryDir)
	if err != nil || len(f.Entries) < 3 {
		t.Fatalf("registry: %v %d", err, len(f.Entries))
	}
	x.entries = f.Entries
	return x
}

func (x notThereFixture) link(t *testing.T, loop int, project string) string {
	t.Helper()
	dir := copyStudioMemoryFixtureNamed(t, project)
	now := time.Now().UTC()
	if err := control.SaveMemoryDir(x.entries[loop].StateDir, control.MemoryDir{Path: dir, By: "example-person", NamedAt: now, Baseline: control.MemoryDirStamp{ModTime: now}}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func notThereWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func notThereMove(t *testing.T, path string) {
	t.Helper()
	if err := os.Rename(path, path+"-moved"); err != nil {
		t.Fatal(err)
	}
}

func (x notThereFixture) damageLink(t *testing.T, loop int) {
	t.Helper()
	notThereWrite(t, filepath.Join(x.entries[loop].StateDir, control.MemoryDirFileName), "{")
}

func (x notThereFixture) damageConfig(t *testing.T, loop int) {
	t.Helper()
	notThereWrite(t, x.entries[loop].ConfigPath, "loop: [")
}

func (x notThereFixture) damageRegistry(t *testing.T) {
	t.Helper()
	notThereWrite(t, filepath.Join(x.registryDir, registry.FileName), "{")
}

func notThereAnswer(t *testing.T, rec *httptest.ResponseRecorder, handled bool, what, text string, status int) string {
	t.Helper()
	body := rec.Body.String()
	if !handled {
		t.Fatalf("%s was not handled", what)
	}
	if text == "" {
		if rec.Code != http.StatusOK || !json.Valid([]byte(body)) {
			t.Errorf("%s: %d %s", what, rec.Code, body)
		}
		return body
	}
	if strings.TrimSpace(body) != text || rec.Code != status {
		t.Errorf("%s: %d %q, want %d %q", what, rec.Code, strings.TrimSpace(body), status, text)
	}
	return body
}

func (x notThereFixture) memory(t *testing.T, tail, text string, status int) string {
	t.Helper()
	s := &studioAPI{memory: newStudioMemory(x.registryDir, nil)}
	rec := httptest.NewRecorder()
	handled := s.serveMemory(rec, httptest.NewRequest(http.MethodGet, "/api/v2/memory/"+tail, nil), "api/v2/memory/"+strings.SplitN(tail, "?", 2)[0])
	return notThereAnswer(t, rec, handled, tail, text, status)
}

func (x notThereFixture) memoryPaths(t *testing.T, project, text string, status int) {
	t.Helper()
	for _, tail := range []string{"index", "recall?q=release", "due", "decisions", "imports", "record/release-tuesdays"} {
		if project != "" {
			sep := "?"
			if strings.Contains(tail, "?") {
				sep = "&"
			}
			tail += sep + "project=" + project
		}
		x.memory(t, tail, text, status)
	}
}

func TestStudioMemorySaysAStoreIsNotThereOnlyAfterReadingEveryLoop(t *testing.T) {
	t.Run("nothing linked", func(t *testing.T) {
		x := newNotThereFixture(t)
		x.memoryPaths(t, "", wantNoStoreNamed, http.StatusNotFound)
		x.memoryPaths(t, "alpha-project", wantNoStoreNamed, http.StatusNotFound)
	})
	t.Run("one unlinked", func(t *testing.T) {
		x := newNotThereFixture(t)
		x.link(t, 0, "alpha-project")
		x.link(t, 1, "beta-project")
		if err := control.ClearMemoryDir(x.entries[0].StateDir); err != nil {
			t.Fatal(err)
		}
		x.memoryPaths(t, "alpha-project", wantNoSuchStore, http.StatusNotFound)
		x.memoryPaths(t, "../alpha-project", wantNoSuchStore, http.StatusNotFound)
		x.memory(t, "index", "", http.StatusOK)
	})
	t.Run("a linked folder is absent", func(t *testing.T) {
		x := newNotThereFixture(t)
		dir := x.link(t, 0, "alpha-project")
		x.link(t, 1, "beta-project")
		notThereMove(t, dir)
		x.memoryPaths(t, "alpha-project", wantStoreUnread, http.StatusServiceUnavailable)
		x.memoryPaths(t, "", wantStoreUnread, http.StatusServiceUnavailable)
		x.memoryPaths(t, "gamma-project", wantNoSuchStore, http.StatusNotFound)
		body := x.memory(t, "index?project=beta-project", "", http.StatusOK)
		if !strings.Contains(body, `"stores":[{"slug":"alpha-project","name":"alpha-project"},{"slug":"beta-project","name":"beta-project"}]`) || strings.Contains(body, filepath.Dir(dir)) {
			t.Errorf("the linked stores are not listed by name only: %s", body)
		}
	})
	t.Run("a second folder of the same name keeps its own slug", func(t *testing.T) {
		x := newNotThereFixture(t)
		dirs := []string{x.link(t, 0, "alpha-project"), x.link(t, 1, "alpha-project")}
		if dirs[1] < dirs[0] {
			dirs[0], dirs[1] = dirs[1], dirs[0]
		}
		notThereMove(t, dirs[0])
		x.memory(t, "index?project=alpha-project", wantStoreUnread, http.StatusServiceUnavailable)
		x.memory(t, "index?project=alpha-project-2", "", http.StatusOK)
	})
	t.Run("a link cannot be read", func(t *testing.T) {
		x := newNotThereFixture(t)
		x.link(t, 0, "alpha-project")
		x.link(t, 1, "beta-project")
		x.damageLink(t, 0)
		x.memoryPaths(t, "alpha-project", wantStoreUnread, http.StatusServiceUnavailable)
		x.memoryPaths(t, "", wantStoreUnread, http.StatusServiceUnavailable)
		x.memory(t, "index?project=beta-project", "", http.StatusOK)
	})
	t.Run("the only link cannot be read", func(t *testing.T) {
		x := newNotThereFixture(t)
		x.link(t, 0, "alpha-project")
		x.damageLink(t, 0)
		x.memoryPaths(t, "", wantStoreUnread, http.StatusServiceUnavailable)
	})
	t.Run("a linked loop's configuration cannot be read", func(t *testing.T) {
		x := newNotThereFixture(t)
		x.link(t, 0, "alpha-project")
		x.link(t, 1, "beta-project")
		x.damageConfig(t, 0)
		for _, tail := range []string{"index", "index?project=alpha-project"} {
			if body := x.memory(t, tail, "", http.StatusOK); !strings.Contains(body, `"store":{"slug":"alpha-project"`) {
				t.Errorf("%s names another store: %s", tail, body)
			}
		}
		x.memory(t, "index?project=beta-project", "", http.StatusOK)
		x.memory(t, "imports?project=alpha-project", wantStoreUnread, http.StatusServiceUnavailable)
	})
	t.Run("a loop with no link has a configuration that cannot be read", func(t *testing.T) {
		x := newNotThereFixture(t)
		x.damageConfig(t, 0)
		x.memoryPaths(t, "", wantStoreUnread, http.StatusServiceUnavailable)
		x.link(t, 1, "beta-project")
		x.memoryPaths(t, "alpha-project", wantStoreUnread, http.StatusServiceUnavailable)
		x.memory(t, "index", "", http.StatusOK)
	})
	t.Run("the loop registry cannot be read", func(t *testing.T) {
		x := newNotThereFixture(t)
		x.link(t, 0, "alpha-project")
		x.damageRegistry(t)
		x.memoryPaths(t, "", wantStoreUnread, http.StatusServiceUnavailable)
		x.memoryPaths(t, "alpha-project", wantStoreUnread, http.StatusServiceUnavailable)
	})
}

func (x notThereFixture) lane(t *testing.T, id, text string, status int) {
	t.Helper()
	s := &studioAPI{work: newStudioWorkReader(x.registryDir, func() time.Time { return dockNow })}
	base := "api/v2/work/" + dockKey(x.entries[0].ID) + "/lanes/" + id
	for _, leaf := range []string{"", "/report", "/diff", "/events", "/events/stream"} {
		rec := httptest.NewRecorder()
		handled := s.serveWork(rec, httptest.NewRequest(http.MethodGet, "/"+base+leaf, nil), nil, "", base+leaf, true)
		notThereAnswer(t, rec, handled, id+leaf, text, status)
	}
	if _, err := s.work.prepareAction(dockKey(x.entries[0].ID), id, studioWorkPrepareRequest{Action: "interrupt"}); err == nil || err.Error() != text {
		t.Errorf("prepare for %s: %v, want %q", id, err, text)
	}
}

func TestStudioWorkSaysALaneIsNotThereOnlyAfterReadingItsRecord(t *testing.T) {
	setup := func(t *testing.T) notThereFixture {
		x := newNotThereFixture(t)
		writeStudioLanes(t, x.entries[0].StateDir, []nativelane.Lane{{ID: "docs-page", Loop: x.entries[0].Loop, Route: "claude-b", Adapter: "claude-code",
			Backend: nativelane.BackendHeadless, Repo: "/private/example/app", Base: "origin/main", Branch: "lt/docs-page", Worktree: "/private/example/wt",
			SpawnedAt: dockNow, State: nativelane.Running}})
		return x
	}
	t.Run("read", func(t *testing.T) {
		x := setup(t)
		x.lane(t, "other-page", wantNoSuchLane, http.StatusNotFound)
		x.damageConfig(t, 1)
		x.lane(t, "other-page", wantNoSuchLane, http.StatusNotFound)
	})
	for name, damage := range map[string]func(*testing.T, notThereFixture){
		"registry":      func(t *testing.T, x notThereFixture) { x.damageRegistry(t) },
		"configuration": func(t *testing.T, x notThereFixture) { x.damageConfig(t, 0) },
		"lane records": func(t *testing.T, x notThereFixture) {
			notThereWrite(t, filepath.Join(nativelane.Dir(x.entries[0].StateDir), "lanes.json"), "{")
		},
		"state folder": func(t *testing.T, x notThereFixture) { notThereMove(t, x.entries[0].StateDir) },
	} {
		t.Run(name+" cannot be read", func(t *testing.T) {
			x := setup(t)
			damage(t, x)
			x.lane(t, "docs-page", wantLaneUnread, http.StatusServiceUnavailable)
			x.lane(t, ".hidden", wantNoSuchLane, http.StatusNotFound)
		})
	}
}

func TestStudioSharedRulesAreNotThereOnlyWhenTheirFolderCouldBeRead(t *testing.T) {
	shared := func(t *testing.T, text string, status int) {
		t.Helper()
		notThereFixture{registryDir: t.TempDir()}.memory(t, "shared", text, status)
	}
	t.Run("absent", func(t *testing.T) {
		_, cortex := studioSharedTestRoot(t)
		shared(t, wantNoShared, http.StatusNotFound)
		if err := os.MkdirAll(filepath.Join(cortex, "shared", "memory"), 0o700); err != nil {
			t.Fatal(err)
		}
		shared(t, wantNoShared, http.StatusNotFound)
	})
	t.Run("no Cortex folder yet", func(t *testing.T) {
		studioSharedTestRoot(t)
		t.Setenv("LOOPTENDER_CORTEX_ROOT", "")
		shared(t, wantNoShared, http.StatusNotFound)
	})
	t.Run("a folder on the path links to one that is gone", func(t *testing.T) {
		root, cortex := studioSharedTestRoot(t)
		if err := os.Symlink(filepath.Join(root, "example-disk"), filepath.Join(cortex, "shared")); err != nil {
			t.Fatal(err)
		}
		shared(t, wantSharedUnread, http.StatusServiceUnavailable)
	})
	t.Run("the folder a person set is gone", func(t *testing.T) {
		_, cortex := studioSharedTestRoot(t)
		notThereMove(t, cortex)
		shared(t, wantSharedUnread, http.StatusServiceUnavailable)
	})
	t.Run("the projects folder cannot be used", func(t *testing.T) {
		_, cortex := studioSharedTestRoot(t)
		if err := os.Mkdir(filepath.Join(cortex, ".git"), 0o700); err != nil {
			t.Fatal(err)
		}
		shared(t, wantSharedUnread, http.StatusServiceUnavailable)
	})
}
