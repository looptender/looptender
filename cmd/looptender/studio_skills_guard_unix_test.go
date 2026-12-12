//go:build darwin || linux

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func studioSkillGuardWorld(t *testing.T) (root, home, accts string, src *studioSkillSource) {
	t.Helper()
	root = skillsTemp(t)
	home = filepath.Join(root, "home")
	accts = filepath.Join(root, "cfg", "accounts")
	skillsWrite(t, filepath.Join(accts, "acct-fox/skills/main/SKILL.md"), skillFixture)
	if err := os.MkdirAll(filepath.Join(accts, "acct-fox/skills/grp"), 0o700); err != nil {
		t.Fatal(err)
	}
	skillsWrite(t, filepath.Join(accts, "acct-bravo/skills/f/SKILL.md"), skillFixture)
	skillsWrite(t, filepath.Join(home, ".claude/skills/own/SKILL.md"), skillFixture)
	src = &studioSkillSource{
		home:     func() (string, error) { return home, nil },
		projects: func() []studioSkillProject { return nil },
		scan:     scanCortexSkills,
		now:      func() time.Time { return time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC) },
		routes: func() studioSkillRouteRead {
			return studioSkillRouteRead{AccountsDir: accts, Folders: []studioSkillRouteFolder{{Path: filepath.Join(accts, "acct-fox/skills"), Layout: "claude",
				Routes: []studioSkillRoute{{Rank: 1, ID: "claude-fox", ProviderName: "Claude Code", Model: "example-large"}}}}}
		},
	}
	return root, home, accts, src
}

func studioSkillGuardBody(t *testing.T, src *studioSkillSource) string {
	t.Helper()
	out, err := src.build(true)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(out)
	return string(body)
}

func TestStudioSkillsWithholdARelativeLinkInsideAFollowedFolder(t *testing.T) {
	_, home, accts, src := studioSkillGuardWorld(t)
	skillLink(t, filepath.Join(accts, "acct-fox/skills/grp"), filepath.Join(home, ".claude/skills/grp"))
	skillLink(t, "../../../acct-bravo/skills/f", filepath.Join(accts, "acct-fox/skills/grp/y"))
	out, err := src.build(true)
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, g := range out.Skills {
		for _, in := range g.Installations {
			if g.Name == "y" && in.Scope == "user" && in.Location == "~/.claude/skills/grp" && in.State == "link_chain_unknown" && in.Path == "" && in.LinkTarget == "" {
				seen = true
			}
		}
	}
	if !seen {
		t.Fatalf("the link inside the followed folder was not observed and withheld: %+v", out.Skills)
	}
	raw, _ := json.Marshal(out)
	body := string(raw)
	if strings.Contains(body, "acct-bravo") || strings.Contains(body, "acct-fox") {
		t.Fatalf("an account folder name was sent: %s", body)
	}
	if !strings.Contains(body, `"path":"~/.claude/skills/own/SKILL.md"`) {
		t.Fatalf("a path outside the accounts directory was withheld: %s", body)
	}
}

func TestStudioSkillsWithholdALinkThroughAnAliasOfTheAccountsDirectory(t *testing.T) {
	root, home, accts, src := studioSkillGuardWorld(t)
	skillLink(t, accts, filepath.Join(root, "alias"))
	skillLink(t, filepath.Join(root, "alias/acct-bravo/skills/f"), filepath.Join(home, ".claude/skills/viaalias"))
	outside := filepath.Join(root, "elsewhere/keep")
	skillsWrite(t, filepath.Join(outside, "SKILL.md"), skillFixture)
	skillLink(t, outside, filepath.Join(home, ".claude/skills/keep"))
	body := studioSkillGuardBody(t, src)
	if strings.Contains(body, "acct-bravo") || strings.Contains(body, "alias/") {
		t.Fatalf("a target through an alias was sent: %s", body)
	}
	if !strings.Contains(body, outside) {
		t.Fatalf("a target outside the accounts directory was withheld: %s", body)
	}
}

func TestStudioSkillsWithholdALinkThatDiffersOnlyInCase(t *testing.T) {
	_, home, accts, src := studioSkillGuardWorld(t)
	upper := filepath.Join(filepath.Dir(accts), "ACCOUNTS")
	skillLink(t, filepath.Join(upper, "acct-bravo/skills/f"), filepath.Join(home, ".claude/skills/upper"))
	body := studioSkillGuardBody(t, src)
	if strings.Contains(body, "acct-bravo") || strings.Contains(body, "ACCOUNTS") {
		t.Fatalf("a case variant of the accounts directory was sent: %s", body)
	}
}

func TestStudioSkillGuardNeverExaminesAnythingInsideTheAccountsDirectory(t *testing.T) {
	root, home, accts, _ := studioSkillGuardWorld(t)
	skillLink(t, accts, filepath.Join(root, "alias"))
	g := newStudioSkillGuard(accts)
	looked := []string{}
	g.lstat = func(p string) (os.FileInfo, error) {
		looked = append(looked, p)
		return os.Lstat(p)
	}
	for _, c := range []struct{ root, path, target string }{
		{filepath.Join(home, ".claude/skills"), filepath.Join(home, ".claude/skills/grp/y/SKILL.md"), "../../../acct-bravo/skills/f"},
		{filepath.Join(home, ".claude/skills"), filepath.Join(home, ".claude/skills/x/SKILL.md"), filepath.Join(root, "alias/acct-bravo/.credentials.json")},
		{filepath.Join(home, ".claude/skills"), filepath.Join(home, ".claude/skills/x/SKILL.md"), filepath.Join(accts, "acct-bravo/.credentials.json")},
	} {
		g.linkOutside(c.root, c.path, c.target)
	}
	for _, p := range looked {
		if strings.HasPrefix(p, accts+string(filepath.Separator)) {
			t.Errorf("the guard examined %s", p)
		}
	}
	if g.linkOutside(filepath.Join(home, ".claude/skills"), filepath.Join(home, ".claude/skills/x/SKILL.md"), filepath.Join(root, "alias/acct-bravo/skills/f")) {
		t.Error("a target through the alias counted as outside")
	}
	broken := newStudioSkillGuard("")
	if broken.outside(filepath.Join(home, ".claude/skills")) {
		t.Error("with no accounts directory to compare, a path counted as outside")
	}
}
