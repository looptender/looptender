//go:build darwin || linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/looptender/looptender/internal/cortexskills"
	"golang.org/x/sys/unix"
)

func skillRoots(paths ...string) []cortexskills.Root {
	r := []cortexskills.Root{}
	for _, p := range paths {
		r = append(r, cortexskills.Root{Path: p, Scope: "project", Layout: "agents"})
	}
	return r
}
func skillLink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}
func TestCortexSkillsLinksAndUniqueFiles(t *testing.T) {
	base := skillsTemp(t)
	a, b := filepath.Join(base, "a"), filepath.Join(base, "b")
	skillsWrite(t, filepath.Join(a, "real/SKILL.md"), skillFixture)
	if err := os.Mkdir(b, 0700); err != nil {
		t.Fatal(err)
	}
	skillLink(t, "../a/real", filepath.Join(b, "alias"))
	skillLink(t, "missing", filepath.Join(b, "broken"))
	skillLink(t, filepath.Join(base, "unselected-absent"), filepath.Join(b, "external"))
	skillLink(t, "alias", filepath.Join(b, "chain"))
	skillLink(t, a, filepath.Join(base, "root-alias"))
	roots, obs := scanCortexSkills(skillRoots(a, b, filepath.Join(base, "root-alias")))
	r := cortexskills.Build(roots, obs, false)
	if r.UniqueFiles != 1 || r.UniqueContents != 1 || r.ReadableInstallations != 3 {
		t.Fatalf("aliases %+v", r)
	}
	codes := map[string]bool{}
	for _, o := range obs {
		codes[o.Code] = true
	}
	for _, code := range []string{"broken_link", "external_link_unknown", "link_chain_unknown"} {
		if !codes[code] {
			t.Fatal("missing", code, codes)
		}
	}
	// Changing an outside target from absent to present must not change its
	// classification: the scanner has no authorization to establish brokenness.
	skillsWrite(t, filepath.Join(base, "unselected-absent/SKILL.md"), "outside-private-body")
	roots, obs = scanCortexSkills(skillRoots(b))
	r = cortexskills.Build(roots, obs, true)
	if r.ReadableInstallations != 0 {
		t.Fatal("followed outside selection")
	}
	for _, o := range obs {
		if strings.Contains(string(o.Data), "outside-private") {
			t.Fatal("outside read")
		}
	}
}
func TestCortexSkillsNoFollowAncestorsAndTargetComponents(t *testing.T) {
	base := skillsTemp(t)
	real := filepath.Join(base, "real")
	skillsWrite(t, filepath.Join(real, "skills/example/SKILL.md"), skillFixture)
	skillLink(t, real, filepath.Join(base, "ancestor"))
	roots, obs := scanCortexSkills(skillRoots(filepath.Join(base, "ancestor/skills")))
	if roots[0].Code != "unsafe_path" || len(obs) != 0 {
		t.Fatal("ancestor followed", roots, obs)
	}
	a := filepath.Join(base, "selected")
	if err := os.Mkdir(a, 0700); err != nil {
		t.Fatal(err)
	}
	skillLink(t, real, filepath.Join(a, "component"))
	skillLink(t, "component/skills/example", filepath.Join(a, "target"))
	skillsWrite(t, filepath.Join(a, "local/SKILL.md"), skillFixture)
	skillLink(t, "component/../local", filepath.Join(a, "interior-parent"))
	roots, obs = scanCortexSkills(skillRoots(a))
	for _, o := range obs {
		if o.Code == "observed" && !strings.Contains(o.Path, "/local/") {
			t.Fatal("target component followed or erased")
		}
	}
	skillLink(t, "missing", filepath.Join(base, "root-missing"))
	roots, _ = scanCortexSkills(skillRoots(filepath.Join(base, "root-missing")))
	if roots[0].Code != "external_link_unknown" {
		t.Fatal("external root classified broken")
	}
}
func TestCortexSkillsSpecialAndUnreadable(t *testing.T) {
	base := skillsTemp(t)
	dir := filepath.Join(base, "fifo")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(dir, "SKILL.md"), 0600); err != nil {
		t.Fatal(err)
	}
	_, obs := scanCortexSkills(skillRoots(base))
	if len(obs) != 1 || obs[0].Code != "unsafe_type" {
		t.Fatal(obs)
	}
	if os.Geteuid() == 0 {
		t.Skip("permission refusal requires unprivileged user")
	}
	p := filepath.Join(base, "denied/SKILL.md")
	skillsWrite(t, p, skillFixture)
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(p, 0600)
	_, obs = scanCortexSkills(skillRoots(base))
	found := false
	for _, o := range obs {
		found = found || o.Code == "unreadable"
	}
	if !found {
		t.Fatal("permission refusal not observed")
	}
	if err := os.Chmod(filepath.Dir(p), 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Dir(p), 0700)
	roots, _ := scanCortexSkills(skillRoots(filepath.Dir(p)))
	if roots[0].Code != "unreadable" {
		t.Fatal(roots)
	}
}
func TestCortexSkillsBounds(t *testing.T) {
	t.Run("entries", func(t *testing.T) {
		base := skillsTemp(t)
		for i := 0; i <= cortexskills.MaxEntries; i++ {
			skillsWrite(t, filepath.Join(base, fmt.Sprintf("asset-%04d", i)), "")
		}
		roots, obs := scanCortexSkills(skillRoots(base))
		if roots[0].Code != "entry_limit" || len(obs) != 0 {
			t.Fatal("unbounded entries")
		}
	})
	t.Run("depth", func(t *testing.T) {
		base := skillsTemp(t)
		skillsWrite(t, filepath.Join(base, "a/b/c/d/e/SKILL.md"), skillFixture)
		roots, obs := scanCortexSkills(skillRoots(base))
		if roots[0].Code != "depth_limit" || len(obs) != 0 {
			t.Fatal("unbounded depth")
		}
	})
	t.Run("files", func(t *testing.T) {
		base := skillsTemp(t)
		for i := 0; i <= cortexskills.MaxFiles; i++ {
			skillsWrite(t, filepath.Join(base, fmt.Sprintf("skill-%04d/SKILL.md", i)), skillFixture)
		}
		_, obs := scanCortexSkills(skillRoots(base))
		if len(obs) != 257 || obs[256].Code != "file_count_limit" {
			t.Fatal("unbounded files", len(obs))
		}
	})
	t.Run("bytes", func(t *testing.T) {
		base := skillsTemp(t)
		skillsWrite(t, filepath.Join(base, "large/SKILL.md"), strings.Repeat("x", cortexskills.MaxFileBytes+1))
		_, obs := scanCortexSkills(skillRoots(base))
		if len(obs) != 1 || obs[0].Code != "file_limit" {
			t.Fatal("unbounded file")
		}
	})
	t.Run("total", func(t *testing.T) {
		base := skillsTemp(t)
		for i := 0; i < 140; i++ {
			skillsWrite(t, filepath.Join(base, fmt.Sprintf("skill-%04d/SKILL.md", i)), strings.Repeat("x", cortexskills.MaxFileBytes))
		}
		_, obs := scanCortexSkills(skillRoots(base))
		total := 0
		limited := false
		for _, o := range obs {
			total += len(o.Data)
			limited = limited || o.Code == "total_bytes_limit"
		}
		if total > cortexskills.MaxTotalBytes || !limited {
			t.Fatal("unbounded total")
		}
	})
	t.Run("bundle", func(t *testing.T) {
		base := skillsTemp(t)
		skillsWrite(t, filepath.Join(base, "SKILL.md"), skillFixture)
		skillsWrite(t, filepath.Join(base, "scripts/deeper/SKILL.md"), "not-an-install")
		_, obs := scanCortexSkills(skillRoots(base))
		if len(obs) != 1 || string(obs[0].Data) != skillFixture {
			t.Fatal("bundle traversal")
		}
	})
}
func TestCortexSkillsNoFollowReplacementRace(t *testing.T) {
	base := skillsTemp(t)
	outside := filepath.Join(base, "outside")
	skillsWrite(t, outside, "outside-private-body")
	selected := filepath.Join(base, "selected")
	skillsWrite(t, filepath.Join(selected, "SKILL.md"), skillFixture)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			temp := filepath.Join(selected, "swap")
			_ = os.Remove(temp)
			if os.Symlink(outside, temp) == nil {
				_ = os.Rename(temp, filepath.Join(selected, "SKILL.md"))
			}
			_ = os.Remove(temp)
			if os.WriteFile(temp, []byte(skillFixture), 0600) == nil {
				_ = os.Rename(temp, filepath.Join(selected, "SKILL.md"))
			}
		}
	}()
	defer func() { close(stop); wg.Wait() }()
	for i := 0; i < 100; i++ {
		_, obs := scanCortexSkills(skillRoots(selected))
		for _, o := range obs {
			if strings.Contains(string(o.Data), "outside-private-body") {
				t.Fatal("symlink race leaked outside bytes")
			}
			if o.Code == "observed" && string(o.Data) != skillFixture {
				t.Fatal("unexpected acquired data")
			}
		}
	}
}
