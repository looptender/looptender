//go:build darwin || linux

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/cortexskills"
	"golang.org/x/sys/unix"
)

func TestStudioSkillsReadOnlyTheSkillsSubfolderOfARouteAccount(t *testing.T) {
	root := skillsTemp(t)
	accountsDir, _ := isolateAccountUseTestUserDir(t, root)
	acct := filepath.Join(accountsDir, "acct-example")
	skillsWrite(t, filepath.Join(acct, "skills/deploy/SKILL.md"), skillFixture)
	skillsWrite(t, filepath.Join(acct, ".credentials.json"), "decoy-credential-body")
	skillsWrite(t, filepath.Join(acct, "settings.json"), "decoy-settings-body")
	skillsWrite(t, filepath.Join(acct, "sessions/one.jsonl"), "decoy-session-body")
	skillLink(t, "../.credentials.json", filepath.Join(acct, "skills/escape"))
	skillLink(t, "..", filepath.Join(acct, "skills/up"))
	skillLink(t, filepath.Join(acct, "sessions"), filepath.Join(acct, "skills/sessions-link"))
	for _, p := range []string{".credentials.json", "settings.json", "sessions"} {
		if err := os.Chmod(filepath.Join(acct, p), 0); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(acct, "sessions"), 0o700) })
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	if err := accounts.Update(accountsDir, func(f *accounts.File) error {
		f.Entries = append(f.Entries, accounts.NewEntry(*f, accounts.Entry{Label: "Example Ship", Provider: "claude-code", Mode: "explicit_directory", Directory: acct,
			CLI: "/example/bin/claude", Workdir: "/example/work"}, "test", now, nil))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	routesFile := filepath.Join(root, "routes.yaml")
	skillsWrite(t, routesFile, "version: 1\nroutes:\n  - {id: claude-plain, provider: claude-code, model: example-large, group: claude-main, enter: headless}\n"+
		"  - {id: claude-second, provider: claude-code, model: example-large, effort: medium, group: claude-second, enter: headless, account_dir: "+acct+"}\n")
	t.Setenv("LOOPTENDER_ROUTES_FILE", routesFile)
	t.Setenv("KEEPGOING_ROUTES_FILE", "")

	var mu sync.Mutex
	statted := []string{}
	spy := func(fd int, name string, st *unix.Stat_t, flags int) error {
		mu.Lock()
		statted = append(statted, name)
		mu.Unlock()
		return unix.Fstatat(fd, name, st, flags)
	}
	var scannedRoots []cortexskills.Root
	src := newStudioSkillSource(&dockReader{accountsDir: ""})
	src.home = func() (string, error) { return filepath.Join(root, "home"), nil }
	src.projects = func() []studioSkillProject { return nil }
	src.now = func() time.Time { return now }
	var observed []cortexskills.Observation
	src.scan = func(roots []cortexskills.Root) ([]cortexskills.Root, []cortexskills.Observation) {
		scannedRoots, observed = scanCortexSkillsWithStat(roots, spy)
		return scannedRoots, observed
	}
	out, err := src.build(false)
	if err != nil {
		t.Fatal(err)
	}
	r := out.Roots[len(out.Roots)-1]
	if r.Scope != "route" || r.Folder != "Route 2 · skills" || r.State != "observed" || r.Skills != 4 {
		t.Errorf("route root: %+v", r)
	}
	for _, rr := range scannedRoots {
		if strings.HasPrefix(rr.Path, accountsDir) && rr.Path != filepath.Join(acct, "skills") {
			t.Errorf("a root outside the skills subfolder was scanned: %s", rr.Path)
		}
	}
	for _, name := range statted {
		if name == ".credentials.json" || name == "settings.json" || name == "sessions" || name == "one.jsonl" {
			t.Errorf("an account file outside skills/ was looked at: %s", name)
		}
	}
	codes := map[string]string{}
	for _, o := range observed {
		codes[filepath.Base(filepath.Dir(o.Path))] = o.Code
		if strings.Contains(string(o.Data), "decoy") {
			t.Errorf("a decoy was read: %s", o.Path)
		}
	}
	if codes["deploy"] != "observed" || codes["escape"] != "external_link_unknown" || codes["up"] != "external_link_unknown" || codes["sessions-link"] != "external_link_unknown" {
		t.Errorf("codes: %v", codes)
	}
	body, _ := json.Marshal(out)
	for _, bad := range []string{"Example Ship", "acct-example", root, "claude-second", "decoy"} {
		if strings.Contains(string(body), bad) {
			t.Errorf("skills carry %q: %s", bad, body)
		}
	}
}
