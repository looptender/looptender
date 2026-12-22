//go:build darwin || linux

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/cortexskills"
	"golang.org/x/sys/unix"
)

type studioSkillGuardWorldT struct {
	root, home, accts string
	folders           []string
	src               *studioSkillSource
}

func studioSkillGuardWorld(t *testing.T) studioSkillGuardWorldT {
	t.Helper()
	root := skillsTemp(t)
	w := studioSkillGuardWorldT{root: root, home: filepath.Join(root, "home"), accts: filepath.Join(root, "Jos\u00e9", "accounts")}
	w.folders = []string{filepath.Join(w.accts, "acct-bravo"), filepath.Join(w.accts, "acct-fox")}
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
			return studioSkillRouteRead{AccountsDir: w.accts, AccountFolders: w.folders, Folders: []studioSkillRouteFolder{{Path: filepath.Join(w.accts, "acct-fox/skills"), Layout: "claude",
				Routes: []studioSkillRoute{{Rank: 1, ID: "claude-fox", ProviderName: "Claude Code", Model: "example-large"}}}}}
		},
	}
	return w
}

func (w studioSkillGuardWorldT) link(t *testing.T, target, at string) {
	t.Helper()
	skillLink(t, target, filepath.Join(w.home, ".claude/skills", at))
}

func (w studioSkillGuardWorldT) spied(t *testing.T, spy *studioSkillGuardSpy) *studioSkillGuard {
	t.Helper()
	g := newStudioSkillGuardWith(w.accts, w.home, w.folders, nil, spy.sys())
	for _, call := range spy.looked {
		if !slices.Contains([]string{"stat acct-bravo", "open acct-bravo", "stat acct-fox", "open acct-fox"}, call) {
			t.Errorf("recording identities looked at %s", call)
		}
	}
	spy.looked = nil
	return g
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
	g := newStudioSkillGuard(w.accts, w.home, w.folders, nil)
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

type studioSkillGuardSpy struct {
	inside   map[[2]uint64]bool
	accounts unix.Stat_t
	bound    string
	swap     map[string]string
	looked   []string
}

func studioSkillIdentityOf(t *testing.T, p string) [2]uint64 {
	t.Helper()
	var st unix.Stat_t
	if err := unix.Stat(p, &st); err != nil {
		t.Fatal(err)
	}
	return [2]uint64{uint64(st.Dev), uint64(st.Ino)}
}

func newStudioSkillGuardSpy(t *testing.T, accts string) *studioSkillGuardSpy {
	t.Helper()
	spy := &studioSkillGuardSpy{inside: map[[2]uint64]bool{}}
	if err := unix.Stat(accts, &spy.accounts); err != nil {
		t.Fatal(err)
	}
	if err := filepath.WalkDir(accts, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			spy.inside[studioSkillIdentityOf(t, p)] = true
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return spy
}

func (spy *studioSkillGuardSpy) check(fd int, op, name string) {
	var st unix.Stat_t
	if fd != unix.AT_FDCWD && unix.Fstat(fd, &st) == nil && spy.inside[[2]uint64{uint64(st.Dev), uint64(st.Ino)}] {
		spy.looked = append(spy.looked, op+" "+name)
	}
}

func (spy *studioSkillGuardSpy) sys() skillSys {
	return skillSys{
		stat: func(fd int, name string, st *unix.Stat_t, flags int) error {
			spy.check(fd, "stat", name)
			err := unix.Fstatat(fd, name, st, flags)
			if err == nil && name == spy.bound {
				st.Dev, st.Ino = spy.accounts.Dev, spy.accounts.Ino
			}
			return err
		},
		readlink: func(fd int, name string, buf []byte) (int, error) {
			spy.check(fd, "readlink", name)
			return unix.Readlinkat(fd, name, buf)
		},
		open: func(fd int, name string, flags int, mode uint32) (int, error) {
			spy.check(fd, "open", name)
			if to, ok := spy.swap[name]; ok {
				return unix.Open(to, flags, mode)
			}
			return unix.Openat(fd, name, flags, mode)
		},
	}
}

func TestStudioSkillGuardRefusesTheAccountsDirectoryByIdentity(t *testing.T) {
	w := studioSkillGuardWorld(t)
	canonicalAccts, err := filepath.EvalSymlinks(w.accts)
	if err != nil {
		t.Fatal(err)
	}
	bound := filepath.Join(w.root, "bound")
	if err := os.Mkdir(bound, 0o700); err != nil {
		t.Fatal(err)
	}
	spy := newStudioSkillGuardSpy(t, w.accts)
	spy.bound = "bound"
	spy.swap = map[string]string{"bound": w.accts}
	g := w.spied(t, spy)
	nfd := strings.Replace(canonicalAccts, "Jos\u00e9", "Jose\u0301", 1)
	if nfd == canonicalAccts {
		t.Fatal("the fixture lost its non-ASCII folder")
	}
	cases := map[string]string{
		"case":      filepath.Join(filepath.Dir(canonicalAccts), "ACCOUNTS/acct-bravo/skills/f/SKILL.md"),
		"nfd":       filepath.Join(nfd, "acct-bravo/skills/f/SKILL.md"),
		"nfc":       filepath.Join(canonicalAccts, "acct-bravo/skills/f/SKILL.md"),
		"bind":      filepath.Join(bound, "acct-bravo/skills/f/SKILL.md"),
		"accounts":  canonicalAccts,
		"dotdot-in": filepath.Join(w.root, "elsewhere") + "/../Jos\u00e9/accounts/acct-bravo/skills/f/SKILL.md",
	}
	if runtime.GOOS == "darwin" {
		firm := "/System/Volumes/Data" + canonicalAccts
		if _, err := os.Stat(firm); err == nil {
			cases["firmlink"] = filepath.Join(firm, "acct-bravo/skills/f/SKILL.md")
		} else {
			t.Log("no firmlink path for this folder")
		}
	}
	for name, p := range cases {
		if got := g.shown(p); got != "" {
			t.Errorf("%s: shown as %q", name, got)
		}
	}
	if len(spy.looked) != 0 {
		t.Errorf("the guard looked inside the accounts directory: %v", spy.looked)
	}
	if got := g.shown(filepath.Join(w.root, "elsewhere/e/SKILL.md")); got == "" {
		t.Error("a path outside was withheld")
	}
	if _, ok := cases["firmlink"]; runtime.GOOS == "darwin" && !ok {
		t.Error("no firmlink case ran on macOS")
	}
}

func TestStudioSkillGuardWithholdsEverythingWhenAnIdentityCannotBeRead(t *testing.T) {
	w := studioSkillGuardWorld(t)
	own := filepath.Join(w.home, ".claude/skills/own/SKILL.md")
	locked := filepath.Join(w.root, "locked")
	if err := os.MkdirAll(filepath.Join(locked, "accounts/acct-x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o700) })
	if os.Geteuid() == 0 {
		t.Skip("permissions do not stop root")
	}
	for name, c := range map[string]struct {
		accts   string
		folders []string
	}{
		"empty":              {"", nil},
		"relative":           {"relative/accounts", nil},
		"a file":             {own, nil},
		"unreadable":         {filepath.Join(locked, "accounts"), nil},
		"account unreadable": {w.accts, append(slices.Clone(w.folders), filepath.Join(locked, "accounts/acct-x"))},
		"account relative":   {w.accts, []string{"acct-fox"}},
	} {
		if got := newStudioSkillGuard(c.accts, w.home, c.folders, nil).shown(own); got != "" {
			t.Errorf("%s: %q was shown", name, got)
		}
	}
	missing := filepath.Join(w.root, "missing/accounts")
	for name, c := range map[string]struct {
		accts   string
		folders []string
	}{
		"read":            {w.accts, w.folders},
		"no accounts":     {missing, []string{filepath.Join(missing, "acct-fox")}},
		"account missing": {w.accts, append(slices.Clone(w.folders), filepath.Join(w.accts, "acct-gone"))},
	} {
		if got := newStudioSkillGuard(c.accts, w.home, c.folders, nil).shown(own); got == "" {
			t.Errorf("%s: an outside path was withheld", name)
		}
	}
}

func TestStudioSkillGuardRefusesAnAccountFolderReachedThroughAnotherView(t *testing.T) {
	w := studioSkillGuardWorld(t)
	view := filepath.Join(w.root, "view")
	if err := os.Mkdir(view, 0o700); err != nil {
		t.Fatal(err)
	}
	spy := newStudioSkillGuardSpy(t, w.accts)
	acct := filepath.Join(w.accts, "acct-bravo")
	if err := unix.Stat(acct, &spy.accounts); err != nil {
		t.Fatal(err)
	}
	spy.bound = "view"
	spy.swap = map[string]string{"view": acct}
	g := w.spied(t, spy)
	if got := g.shown(filepath.Join(view, "skills/f/SKILL.md")); got != "" {
		t.Errorf("a view of an account folder was shown as %q", got)
	}
	if len(spy.looked) != 0 {
		t.Errorf("the guard looked inside an account folder: %v", spy.looked)
	}
}

func TestStudioSkillsWithholdEveryPathWhenTheAccountsDirectoryIsReplacedMidBuild(t *testing.T) {
	w := studioSkillGuardWorld(t)
	if !slices.ContainsFunc(studioSkillEmitted(w.build(t)), func(v string) bool { return v != "" }) {
		t.Fatal("the control build withheld every path")
	}
	w.src.scan = func(roots []cortexskills.Root) ([]cortexskills.Root, []cortexskills.Observation) {
		scanned, obs := scanCortexSkills(roots)
		if err := os.Rename(w.accts, w.accts+"-old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(w.accts, 0o700); err != nil {
			t.Fatal(err)
		}
		return scanned, obs
	}
	out := w.build(t)
	for _, v := range studioSkillEmitted(out) {
		if v != "" {
			t.Errorf("%q was sent after the accounts directory was replaced", v)
		}
	}
}

func TestStudioSkillGuardNeverExaminesAnythingInsideTheAccountsDirectory(t *testing.T) {
	w := studioSkillGuardWorld(t)
	skillLink(t, w.accts, filepath.Join(w.root, "alias"))
	skillLink(t, filepath.Join(w.accts, "acct-fox"), filepath.Join(w.home, "foxalias"))
	spy := newStudioSkillGuardSpy(t, w.accts)
	g := w.spied(t, spy)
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
	if len(spy.looked) != 0 {
		t.Errorf("the guard looked inside the accounts directory: %v", spy.looked)
	}
}

func TestStudioSkillGuardRefusesAFolderSwappedBetweenLookAndOpen(t *testing.T) {
	w := studioSkillGuardWorld(t)
	outside := filepath.Join(w.root, "elsewhere/e/SKILL.md")
	skillsWrite(t, filepath.Join(w.root, "decoy/e/SKILL.md"), skillFixture)
	spy := newStudioSkillGuardSpy(t, w.accts)
	for _, to := range []string{w.accts, filepath.Join(w.root, "decoy")} {
		spy.swap = map[string]string{"elsewhere": to}
		if got := w.spied(t, spy).shown(outside); got != "" {
			t.Errorf("elsewhere swapped for %s: %q shown", filepath.Base(to), got)
		}
	}
	spy.swap = nil
	if got := w.spied(t, spy).shown(outside); got == "" {
		t.Error("without the swap the outside path was withheld")
	}
}

func TestStudioSkillsWithholdEveryPathWhenTheCatalogCannotBeRead(t *testing.T) {
	w := studioSkillGuardWorld(t)
	w.src.routes = func() studioSkillRouteRead {
		return studioSkillRouteRead{AccountsDir: w.accts, Problem: "catalog_unreadable"}
	}
	for _, v := range studioSkillEmitted(w.build(t)) {
		if v != "" {
			t.Errorf("%q was sent without the catalog's account folders", v)
		}
	}
}

func (w studioSkillGuardWorldT) moved(t *testing.T, from, name string) string {
	t.Helper()
	to := filepath.Join(w.root, name)
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	return to
}

func (w studioSkillGuardWorldT) emptyCatalog() {
	w.src.routes = func() studioSkillRouteRead { return studioSkillRouteRead{AccountsDir: w.accts} }
}

func (w studioSkillGuardWorldT) wantOnlyOutside(t *testing.T, out studioSkills, withheld ...string) {
	t.Helper()
	for _, at := range withheld {
		in, ok := studioSkillCopy(out, at)
		if !ok {
			t.Errorf("%s was not observed", at)
		} else if in.Path != "" || in.LinkTarget != "" {
			t.Errorf("%s sent path %q and link target %q", at, in.Path, in.LinkTarget)
		}
	}
	if keep, ok := studioSkillCopy(out, "keep"); !ok || keep.LinkTarget != filepath.Join(w.root, "elsewhere/e/SKILL.md") {
		t.Errorf("the link to an unrelated folder: %+v %v", keep, ok)
	}
	if own, ok := studioSkillCopy(out, "fictional-private-name"); !ok || own.Path != "~/.claude/skills/own/SKILL.md" {
		t.Errorf("own copy: %+v %v", own, ok)
	}
}

func TestStudioSkillsWithholdAnAccountsDirectoryMovedBetweenRequests(t *testing.T) {
	for name, c := range map[string]struct {
		firstIdentifiers bool
		firstProblem     string
		recreated        bool
	}{
		"seen with identifiers":           {firstIdentifiers: true},
		"seen without identifiers":        {},
		"seen with an unreadable catalog": {firstIdentifiers: true, firstProblem: "catalog_unreadable"},
		"an empty directory in its place": {firstIdentifiers: true, recreated: true},
	} {
		t.Run(name, func(t *testing.T) {
			w := studioSkillGuardWorld(t)
			if c.firstProblem != "" {
				w.src.routes = func() studioSkillRouteRead {
					return studioSkillRouteRead{AccountsDir: w.accts, Problem: c.firstProblem}
				}
			}
			if _, err := w.src.build(c.firstIdentifiers); err != nil {
				t.Fatal(err)
			}
			to := w.moved(t, w.accts, "moved-accounts")
			w.emptyCatalog()
			if c.recreated {
				if err := os.Mkdir(w.accts, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			w.link(t, filepath.Join(to, "acct-bravo/skills/f"), "f")
			w.link(t, filepath.Join(w.root, "elsewhere/e"), "keep")
			for range 2 {
				out := w.build(t)
				w.wantOnlyOutside(t, out, "f")
				if body, _ := json.Marshal(out); strings.Contains(string(body), "acct-bravo") {
					t.Errorf("sent the account folder's name: %s", body)
				}
			}
		})
	}
}

func TestStudioSkillsWithholdAnAccountFolderMovedBetweenRequests(t *testing.T) {
	w := studioSkillGuardWorld(t)
	w.build(t)
	to := w.moved(t, w.folders[0], "acct-moved")
	w.link(t, filepath.Join(to, "skills/f"), "f")
	w.link(t, filepath.Join(w.root, "elsewhere/e"), "keep")
	w.wantOnlyOutside(t, w.build(t), "f")
}

func TestStudioSkillsKeepSendingOutsidePathsOnceTheAccountsDirectoryReturns(t *testing.T) {
	w := studioSkillGuardWorld(t)
	w.link(t, filepath.Join(w.accts, "acct-bravo/skills/f"), "f")
	w.link(t, filepath.Join(w.root, "elsewhere/e"), "keep")
	w.wantOnlyOutside(t, w.build(t), "f")
	to := w.moved(t, w.accts, "moved-accounts")
	w.wantOnlyOutside(t, w.build(t), "f")
	if err := os.Rename(to, w.accts); err != nil {
		t.Fatal(err)
	}
	w.wantOnlyOutside(t, w.build(t), "f")
}

func TestStudioSkillsWithoutAnAccountsDirectorySendOutsidePaths(t *testing.T) {
	w := studioSkillGuardWorld(t)
	to := w.moved(t, w.accts, "never-seen")
	w.emptyCatalog()
	w.link(t, filepath.Join(to, "acct-bravo/skills/f"), "f")
	w.link(t, filepath.Join(w.root, "elsewhere/e"), "keep")
	for range 2 {
		out := w.build(t)
		w.wantOnlyOutside(t, out)
		if in, ok := studioSkillCopy(out, "f"); !ok || in.LinkTarget != filepath.Join(to, "acct-bravo/skills/f/SKILL.md") {
			t.Errorf("a folder this process never saw as the accounts directory: %+v %v", in, ok)
		}
	}
	if len(w.src.past) != 0 {
		t.Errorf("remembered %d identities with no accounts directory", len(w.src.past))
	}
}
