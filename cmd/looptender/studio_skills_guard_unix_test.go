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

type studioSkillGuardWorldT struct {
	root, home, accts string
	src               *studioSkillSource
}

func studioSkillGuardWorld(t *testing.T) studioSkillGuardWorldT {
	t.Helper()
	root := skillsTemp(t)
	w := studioSkillGuardWorldT{root: root, home: filepath.Join(root, "home"), accts: filepath.Join(root, "cfg", "accounts")}
	skillsWrite(t, filepath.Join(w.accts, "acct-fox/skills/main/SKILL.md"), skillFixture)
	if err := os.MkdirAll(filepath.Join(w.accts, "acct-fox/skills/grp"), 0o700); err != nil {
		t.Fatal(err)
	}
	skillsWrite(t, filepath.Join(w.accts, "acct-bravo/skills/f/SKILL.md"), skillFixture)
	skillsWrite(t, filepath.Join(w.home, ".claude/skills/own/SKILL.md"), skillFixture)
	skillsWrite(t, filepath.Join(root, "elsewhere/e/SKILL.md"), skillFixture)
	w.src = &studioSkillSource{
		home:     func() (string, error) { return w.home, nil },
		projects: func() []studioSkillProject { return nil },
		scan:     scanCortexSkills,
		now:      func() time.Time { return time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC) },
		routes: func() studioSkillRouteRead {
			return studioSkillRouteRead{AccountsDir: w.accts, Folders: []studioSkillRouteFolder{{Path: filepath.Join(w.accts, "acct-fox/skills"), Layout: "claude",
				Routes: []studioSkillRoute{{Rank: 1, ID: "claude-fox", ProviderName: "Claude Code", Model: "example-large"}}}}}
		},
	}
	return w
}

func (w studioSkillGuardWorldT) link(t *testing.T, target, at string) {
	t.Helper()
	skillLink(t, target, filepath.Join(w.home, ".claude/skills", at))
}

func (w studioSkillGuardWorldT) build(t *testing.T) studioSkills {
	t.Helper()
	out, err := w.src.build(true)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func studioSkillCopy(out studioSkills, name string) (studioSkillInstall, bool) {
	for _, g := range out.Skills {
		for _, in := range g.Installations {
			if in.Scope == "user" && g.Name == name {
				return in, true
			}
		}
	}
	return studioSkillInstall{}, false
}

func studioSkillEmitted(out studioSkills) []string {
	vals := []string{}
	for _, r := range out.Roots {
		vals = append(vals, r.Path)
	}
	for _, g := range out.Skills {
		for _, in := range g.Installations {
			vals = append(vals, in.Path, in.LinkTarget)
		}
	}
	return vals
}

func TestStudioSkillsSendOnlyCanonicalLocationsOutsideTheAccountsDirectory(t *testing.T) {
	w := studioSkillGuardWorld(t)
	skillLink(t, filepath.Join(w.accts, "acct-fox"), filepath.Join(w.home, "foxalias"))
	skillLink(t, filepath.Join(w.accts, "acct-fox"), filepath.Join(w.home, ".claude/acctlink"))
	skillLink(t, w.accts, filepath.Join(w.root, "alias"))
	skillLink(t, "../../../acct-bravo/skills/f", filepath.Join(w.accts, "acct-fox/skills/grp/y"))
	w.link(t, filepath.Join(w.accts, "acct-fox/skills/grp"), "grp")
	w.link(t, filepath.Join(w.home, "foxalias")+"/../acct-bravo/skills/f", "dotdot")
	w.link(t, "../acctlink/../acct-bravo/skills/f", "reldotdot")
	w.link(t, filepath.Join(w.accts, "acct-fox")+"/../../../elsewhere/e", "enters")
	w.link(t, filepath.Join(w.root, "alias/acct-bravo/skills/f"), "viaalias")
	w.link(t, filepath.Join(filepath.Dir(w.accts), "ACCOUNTS/acct-bravo/skills/f"), "upper")
	w.link(t, filepath.Join(w.root, "elsewhere/e"), "keep")
	w.link(t, w.root+"/elsewhere/../elsewhere/e", "keepdotdot")
	w.link(t, filepath.Join(w.root, "elsewhere/gone"), "dangling")
	out := w.build(t)
	for _, at := range []string{"dotdot", "reldotdot", "enters", "viaalias", "upper", "dangling", "keepdotdot"} {
		in, ok := studioSkillCopy(out, at)
		if !ok {
			t.Errorf("%s was not observed", at)
			continue
		}
		if in.LinkTarget != "" || in.Path != "" {
			t.Errorf("%s sent path %q and link target %q", at, in.Path, in.LinkTarget)
		}
	}
	if y, ok := studioSkillCopy(out, "y"); !ok || y.Path != "" || y.LinkTarget != "" {
		t.Errorf("the link inside the followed folder: %+v %v", y, ok)
	}
	canonicalRoot, err := filepath.EvalSymlinks(w.root)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(canonicalRoot, "elsewhere/e/SKILL.md")
	for _, at := range []string{"keep"} {
		in, ok := studioSkillCopy(out, at)
		if !ok || in.LinkTarget != want {
			t.Errorf("%s: want the canonical outside location %q, got %+v", at, want, in)
		}
	}
	g := newStudioSkillGuard(w.accts, w.home)
	for _, at := range []string{"dotdot", "reldotdot", "enters", "viaalias", "upper", "dangling"} {
		if got := g.shown(filepath.Join(w.home, ".claude/skills", at, "SKILL.md")); got != "" {
			t.Errorf("the guard showed %s as %q", at, got)
		}
		if got := g.shown(filepath.Join(w.home, ".claude/skills", at)); got != "" {
			t.Errorf("the guard showed the folder %s as %q", at, got)
		}
	}
	if got := g.shown(filepath.Join(w.home, ".claude/skills/keepdotdot/SKILL.md")); got != want {
		t.Errorf("the guard resolves keepdotdot to %q, want %q", got, want)
	}
	if own, ok := studioSkillCopy(out, "fictional-private-name"); !ok || own.Path != "~/.claude/skills/own/SKILL.md" {
		t.Errorf("own copy: %+v", own)
	}
	body, _ := json.Marshal(out)
	for _, bad := range []string{"acct-bravo", "acct-fox", "foxalias", "acctlink", "alias/", "ACCOUNTS", "elsewhere/gone", "/.."} {
		if strings.Contains(string(body), bad) {
			t.Errorf("sent %q: %s", bad, body)
		}
	}
	for _, v := range studioSkillEmitted(out) {
		if v == "" {
			continue
		}
		full := v
		if rest, ok := strings.CutPrefix(v, "~"); ok {
			full = filepath.Join(w.home, rest)
		}
		for _, part := range strings.Split(v, "/") {
			if part == ".." || part == "." {
				t.Errorf("%q has a %q component", v, part)
			}
		}
		canonical, err := filepath.EvalSymlinks(full)
		if err != nil || (canonical != full && !strings.HasPrefix(v, "~")) {
			t.Errorf("%q is not its own canonical form (%q, %v)", v, canonical, err)
		}
		if strings.HasPrefix(v, "~") {
			home, _ := filepath.EvalSymlinks(w.home)
			if canonical != filepath.Join(home, strings.TrimPrefix(v, "~")) {
				t.Errorf("%q does not resolve to itself under home: %q", v, canonical)
			}
		}
	}
}

func TestStudioSkillGuardNeverExaminesAnythingInsideTheAccountsDirectory(t *testing.T) {
	w := studioSkillGuardWorld(t)
	skillLink(t, w.accts, filepath.Join(w.root, "alias"))
	skillLink(t, filepath.Join(w.accts, "acct-fox"), filepath.Join(w.home, "foxalias"))
	looked := []string{}
	sys := studioSkillGuardSys{
		lstat: func(p string) (os.FileInfo, error) {
			looked = append(looked, p)
			return os.Lstat(p)
		},
		readlink: os.Readlink,
	}
	g := newStudioSkillGuardWith(w.accts, w.home, sys)
	canonicalAccts, err := filepath.EvalSymlinks(w.accts)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		filepath.Join(w.root, "alias/acct-bravo/.credentials.json"),
		filepath.Join(w.accts, "acct-bravo/.credentials.json"),
		filepath.Join(w.home, "foxalias") + "/../acct-bravo/.credentials.json",
		filepath.Join(w.accts, "acct-fox") + "/../../../elsewhere/e",
	} {
		if got := g.shown(p); got != "" {
			t.Errorf("%s was shown as %q", p, got)
		}
	}
	for _, p := range looked {
		if strings.HasPrefix(p, canonicalAccts+string(filepath.Separator)) || strings.HasPrefix(p, w.accts+string(filepath.Separator)) {
			t.Errorf("the guard examined %s", p)
		}
	}
	if newStudioSkillGuard("", w.home).shown(filepath.Join(w.home, ".claude/skills/own/SKILL.md")) != "" {
		t.Error("with no accounts directory to compare, a path was shown")
	}
}
