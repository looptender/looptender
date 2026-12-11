//go:build darwin || linux

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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

func TestCortexSkillsVanishedChildCoverage(t *testing.T) {
	for _, earlier := range []string{"none", "depth_limit", "entry_limit"} {
		t.Run(earlier, func(t *testing.T) {
			base := skillsTemp(t)
			selected := filepath.Join(base, ".agents/skills")
			vanished := filepath.Join(selected, "z-fictional-private-vanished")
			if err := os.MkdirAll(vanished, 0700); err != nil {
				t.Fatal(err)
			}
			switch earlier {
			case "depth_limit":
				skillsWrite(t, filepath.Join(selected, "a/b/c/d/e/SKILL.md"), skillFixture)
			case "entry_limit":
				for i := 0; i < cortexskills.MaxEntries; i++ {
					skillsWrite(t, filepath.Join(selected, "a", fmt.Sprintf("asset-%04d", i)), "")
				}
			}
			removed := false
			scan := func(roots []cortexskills.Root) ([]cortexskills.Root, []cortexskills.Observation) {
				return scanCortexSkillsWithStat(roots, func(fd int, name string, st *unix.Stat_t, flags int) error {
					if name == filepath.Base(vanished) {
						if err := os.Remove(vanished); err != nil {
							t.Fatal(err)
						}
						removed = true
					}
					return unix.Fstatat(fd, name, st, flags)
				})
			}
			var out, stderr bytes.Buffer
			code := cortexSkillsCommandScan(env{stdout: &out, stderr: &stderr}, []string{"inventory", "--user=false", "--project", base, "--json"}, func() (string, error) { t.Fatal("unexpected user root lookup"); return "", nil }, scan)
			if !removed {
				t.Fatal("fixture did not remove enumerated child")
			}
			var report cortexskills.Report
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
			if code != 1 || report.Coverage != "incomplete" {
				t.Fatalf("vanished child cleared incompleteness: exit=%d coverage=%s", code, report.Coverage)
			}
			expected := earlier
			if expected == "none" {
				expected = "changed_during_scan"
			}
			root := report.Roots[4]
			if root.State != expected || root.Coverage != "incomplete" {
				t.Fatalf("lost first failure: state=%s coverage=%s want=%s", root.State, root.Coverage, expected)
			}
			if strings.Contains(out.String()+stderr.String(), "fictional-private") || strings.Contains(out.String()+stderr.String(), base) {
				t.Fatal("failure output leaked path")
			}
			for _, r := range report.Roots[:4] {
				if r.State != "missing" || r.Coverage != "complete_selected_scope" {
					t.Fatal("initial missing root changed", r)
				}
			}
		})
	}
}

func TestCortexSkillsRecordWhenAReadableCopyWasModified(t *testing.T) {
	base := skillsTemp(t)
	a := filepath.Join(base, "a")
	file := filepath.Join(a, "real/SKILL.md")
	skillsWrite(t, file, skillFixture)
	when := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	if err := os.Chtimes(file, when, when); err != nil {
		t.Fatal(err)
	}
	skillLink(t, "missing", filepath.Join(a, "broken"))
	_, obs := scanCortexSkills(skillRoots(a))
	seen := 0
	for _, o := range obs {
		switch o.Code {
		case "observed":
			seen++
			if !o.ModTime.Equal(when) {
				t.Errorf("modified time %v, want %v", o.ModTime, when)
			}
		default:
			if !o.ModTime.IsZero() {
				t.Errorf("%s copy has a modified time", o.Code)
			}
		}
	}
	if seen != 1 {
		t.Fatalf("readable copies: %d", seen)
	}
}

func TestCortexSkillsSkipSyncTrashAndStagingButReadOtherHiddenFolders(t *testing.T) {
	base := skillsTemp(t)
	root := filepath.Join(base, "skills")
	skillsWrite(t, filepath.Join(root, "example/SKILL.md"), skillFixture)
	skillsWrite(t, filepath.Join(root, ".system/bundled/SKILL.md"), skillFixture)
	skillsWrite(t, filepath.Join(root, ".trash/123/removed/SKILL.md"), skillFixture)
	skillsWrite(t, filepath.Join(root, "synced/account/.staging/1/.replaced-1/deeper/SKILL.md"), skillFixture)
	skillsWrite(t, filepath.Join(root, "synced/account/shared/SKILL.md"), skillFixture)
	roots, obs := scanCortexSkills(skillRoots(root))
	if roots[0].Code != "observed" || strings.Join(roots[0].Skipped, ",") != ".trash,synced/account/.staging" {
		t.Fatalf("root: %+v", roots[0])
	}
	paths := []string{}
	for _, o := range obs {
		rel, _ := filepath.Rel(root, o.Path)
		paths = append(paths, rel)
	}
	if strings.Join(paths, ",") != ".system/bundled/SKILL.md,example/SKILL.md,synced/account/shared/SKILL.md" {
		t.Fatalf("read: %v", paths)
	}
	r := cortexskills.Build(roots, obs, false)
	if r.Roots[0].SkippedFolders != 2 || r.Roots[0].Skipped != nil || r.Coverage != "complete_selected_scope" {
		t.Fatalf("report: %+v", r.Roots[0])
	}
}

func TestCortexSkillsSayWhereADepthLimitStoppedTheRead(t *testing.T) {
	base := skillsTemp(t)
	root := filepath.Join(base, "skills")
	skillsWrite(t, filepath.Join(root, "a/b/c/d/e/SKILL.md"), skillFixture)
	skillsWrite(t, filepath.Join(root, "shallow/SKILL.md"), skillFixture)
	roots, obs := scanCortexSkills(skillRoots(root))
	if roots[0].Code != "depth_limit" || roots[0].StoppedAt != "a/b/c/d/e" || len(obs) != 1 {
		t.Fatalf("root: %+v %d", roots[0], len(obs))
	}
	if r := cortexskills.Build(roots, obs, true); r.Roots[0].StoppedAt != "a/b/c/d/e" {
		t.Fatalf("private report: %+v", r.Roots[0])
	}
	if r := cortexskills.Build(roots, obs, false); r.Roots[0].StoppedAt != "" {
		t.Fatalf("redacted report: %+v", r.Roots[0])
	}
}
