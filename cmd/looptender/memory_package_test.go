package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/memoryresources"
)

func TestMemoryPackageParentPolicy(t *testing.T) {
	for _, c := range []struct {
		name  string
		mode  os.FileMode
		owner uint32
		want  bool
	}{
		{"private", os.ModeDir | 0700, 501, true}, {"readonly others", os.ModeDir | 0755, 501, true},
		{"group writable", os.ModeDir | 0770, 501, false}, {"shared nonsticky", os.ModeDir | 0777, 0, false},
		{"root sticky", os.ModeDir | os.ModeSticky | 0777, 0, true}, {"own sticky", os.ModeDir | os.ModeSticky | 0777, 501, true},
		{"foreign sticky", os.ModeDir | os.ModeSticky | 0777, 502, false}, {"foreign private", os.ModeDir | 0700, 502, false},
		{"file", 0600, 501, false}, {"symlink", os.ModeSymlink | 0777, 501, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if memoryParentPolicy(c.mode, c.owner, 501) != c.want {
				t.Fatal("unsafe parent policy")
			}
		})
	}
}
func TestMemoryPackageTempParentRefusals(t *testing.T) {
	memorySupported(t)
	p := t.TempDir()
	if _, e := memoryTempParent(p); e != nil {
		t.Fatal(e)
	}
	if _, e := memoryTempParent("relative"); e == nil {
		t.Fatal("relative parent accepted")
	}
	if os.WriteFile(filepath.Join(p, ".git"), nil, 0600) != nil {
		t.Fatal("fixture")
	}
	if _, e := newMemoryStage(p, nil); e == nil {
		t.Fatal("staged inside checkout")
	}
	entries, _ := os.ReadDir(p)
	if len(entries) != 1 {
		t.Fatal("refusal wrote stage")
	}
	if os.Remove(filepath.Join(p, ".git")) != nil {
		t.Fatal("fixture")
	}
	if os.Chmod(p, 0777) != nil {
		t.Fatal("fixture")
	}
	defer os.Chmod(p, 0700)
	if _, e := newMemoryStage(p, nil); e == nil {
		t.Fatal("untrusted parent accepted")
	}
}
func packageStage(t *testing.T) *memoryStage {
	t.Helper()
	memorySupported(t)
	b, e := memoryresources.Embedded()
	if e != nil {
		t.Fatal(e)
	}
	s, e := newMemoryStage(t.TempDir(), b.Members)
	if e != nil {
		t.Fatal(e)
	}
	return s
}
func TestMemoryPackageExactTreeAndCleanup(t *testing.T) {
	s := packageStage(t)
	if s.validate() != nil {
		t.Fatal("valid stage refused")
	}
	if s.cleanup() != nil {
		t.Fatal("cleanup failed")
	}
	if _, e := os.Lstat(s.root); !os.IsNotExist(e) {
		t.Fatal("stage retained")
	}
}
func TestMemoryPackageChangedTreeRefuses(t *testing.T) {
	for _, mode := range []string{"extra", "changed", "missing", "symlink", "public", "directory mode", "root mode"} {
		t.Run(mode, func(t *testing.T) {
			s := packageStage(t)
			p := filepath.Join(s.root, "continuity/memory.py")
			switch mode {
			case "extra":
				memoryTestWrite(t, filepath.Join(s.root, "continuity/extra.py"), []byte("# unexpected"))
			case "changed":
				memoryTestWrite(t, p, []byte("# changed"))
			case "missing":
				if os.Remove(p) != nil {
					t.Fatal("fixture")
				}
			case "symlink":
				target := filepath.Join(t.TempDir(), "sentinel")
				memoryTestWrite(t, target, []byte("retained"))
				if os.Remove(p) != nil || os.Symlink(target, p) != nil {
					t.Fatal("fixture")
				}
			case "public":
				if os.Chmod(p, 0644) != nil {
					t.Fatal("fixture")
				}
			case "directory mode":
				if os.Chmod(filepath.Dir(p), 0755) != nil {
					t.Fatal("fixture")
				}
			case "root mode":
				if os.Chmod(s.root, 0755) != nil {
					t.Fatal("fixture")
				}
			}
			if s.validate() == nil || s.cleanup() == nil {
				t.Fatal("changed tree accepted or cleaned")
			}
			if _, e := os.Lstat(s.root); e != nil {
				t.Fatal("uncertain stage removed")
			}
		})
	}
}

type memoryUnknownInfo struct{ os.FileInfo }

func (memoryUnknownInfo) Sys() any { return nil }
func TestMemoryPackageIdentityRefusesReplacement(t *testing.T) {
	for _, mode := range []string{"replaced", "missing", "unknown", "symlink", "subdirectory"} {
		t.Run(mode, func(t *testing.T) {
			s := packageStage(t)
			original := s.root
			p := original
			if mode == "subdirectory" {
				p = filepath.Join(original, "continuity/core")
			}
			if mode == "unknown" {
				s.stat = func(p string) (os.FileInfo, error) {
					f, e := os.Lstat(p)
					if e != nil {
						return nil, e
					}
					return memoryUnknownInfo{f}, nil
				}
			} else {
				if e := os.Rename(p, p+"-owned-original"); e != nil {
					t.Fatal(e)
				}
				if mode == "symlink" {
					if os.Symlink(p+"-owned-original", p) != nil {
						t.Fatal("fixture")
					}
				} else if mode == "replaced" {
					b, e := memoryresources.Embedded()
					if e != nil {
						t.Fatal(e)
					}
					other, e := newMemoryStage(filepath.Dir(original), b.Members)
					if e != nil {
						t.Fatal(e)
					}
					if e = os.Rename(other.root, p); e != nil {
						t.Fatal(e)
					}
				} else if mode != "missing" {
					if os.Mkdir(p, 0700) != nil {
						t.Fatal("fixture")
					}
					memoryTestWrite(t, filepath.Join(p, "sentinel"), []byte("retained"))
				}
			}
			if s.validate() == nil || s.cleanup() == nil {
				t.Fatal("unknown/replacement stage accepted")
			}
			if mode == "replaced" {
				if raw, e := os.ReadFile(filepath.Join(p, "continuity/memory.py")); e != nil || len(raw) == 0 {
					t.Fatal("exact replacement removed")
				}
			}
			if mode == "subdirectory" {
				raw, e := os.ReadFile(filepath.Join(p, "sentinel"))
				if e != nil || string(raw) != "retained" {
					t.Fatal("replacement removed")
				}
			}
			if mode == "symlink" {
				if info, e := os.Lstat(p); e != nil || info.Mode()&os.ModeSymlink == 0 {
					t.Fatal("replacement link removed")
				}
			}
		})
	}
}
func TestMemoryPackageOutputWaitsForCleanup(t *testing.T) {
	memorySupported(t)
	python, e := memoryPython()
	if e != nil {
		t.Fatal("Python required", e)
	}
	for _, mode := range []string{"success", "cleanup failure", "post change", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			body := "import os\nassert os.getcwd() != os.path.dirname(__file__)\nprint(" + string(memoryTestJSON(t, string(memoryTestJSON(t, memoryTestEnvelope("complete\n"))))) + ")\n"
			if mode == "post change" {
				body += "open('unexpected', 'w').write('fictional')\n"
			}
			body = "if __name__ == '__main__':\n    " + strings.ReplaceAll(body, "\n", "\n    ") + "\n"
			root := memoryTestSource(t, body)
			selection, e := selectMemorySource(root)
			if e != nil {
				t.Fatal(e)
			}
			stage, e := newMemoryStage(t.TempDir(), nil)
			if e != nil {
				t.Fatal(e)
			}
			if mode == "cleanup failure" {
				stage.remove = func(string) error { return errors.New("fictional cleanup failure") }
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "cancel" {
				cancel()
			}
			b, e := memoryRunStaged(ctx, stage, selection, python, false, "brief", []string{"brief"}, 1000)
			if mode == "success" {
				if e != nil || string(b) != "complete\n" {
					t.Fatal("bootstrap did not execute main", e)
				}
			} else if e == nil || len(b) != 0 {
				t.Fatal("output escaped failed cleanup or validation")
			}
			_, statErr := os.Lstat(stage.root)
			if mode == "success" || mode == "cancel" {
				if !os.IsNotExist(statErr) {
					t.Fatal("owned stage not cleaned")
				}
			} else if statErr != nil {
				t.Fatal("uncertain stage removed")
			}
		})
	}
}
func TestMemoryPackageSetupAvailabilityPreservesRows(t *testing.T) {
	isolateMemorySetupHome(t)
	memorySupported(t)
	// A valid path to an unexecuted stand-in is only interpreter_unverified.
	parent := t.TempDir()
	t.Setenv("TMPDIR", filepath.Join(parent, "missing-temp"))
	directory := filepath.Join(parent, "registry")
	config := filepath.Join(parent, "missing-config")
	checkRows := func(out string) {
		t.Helper()
		var r memorySetupReport
		if json.Unmarshal([]byte(out), &r) != nil || r.Version != 2 || r.Inventory == nil {
			t.Fatal(out)
		}
		if len(r.Inventory.Sources) != 1 || r.Inventory.Sources[0].Ref != inventoryRef("registry:0:"+memoryDigest(directory)) || r.Inventory.Sources[0].Status != "missing_required" || r.Inventory.Sources[0].Entries != nil {
			t.Fatal("registry row changed", out)
		}
		rows := r.Inventory.Occurrences
		if len(rows) != 1 || rows[0].Ref != inventoryRef("explicit_config", "explicit:0:"+memoryDigest(config)) || rows[0].SourceRef != inventoryRef("explicit_config") || rows[0].Status != "unavailable" || rows[0].Private != nil {
			t.Fatal("opaque occurrence lost", out)
		}
		refs := r.ReferenceInventory
		if refs == nil || refs.Status != "observed" || refs.Producer == nil || len(refs.Selection) != 2 || len(refs.Producer.Observations) != 2 || refs.ConfigCoverageComplete || r.Inventory.ConfigCoverageComplete {
			t.Fatal("resource availability erased composite", out)
		}
		for i, role := range []string{"current_setup_root", "legacy_setup_root"} {
			if refs.Selection[i].Role != role {
				t.Fatal("default role lost", out)
			}
		}

	}
	code, out := memoryTestCall("setup", "--all", "--preview", "--json", "--directory", directory, "--config", config)
	checkRows(out)
	if code == 0 || !strings.Contains(out, "embedded_resources_verified_interpreter_unverified") {
		t.Fatal("default setup availability or references lost", code, out)
	}
	t.Setenv("PATH", t.TempDir())
	code, out = memoryTestCall("setup", "--all", "--preview", "--json", "--directory", directory, "--config", config)
	checkRows(out)
	if code == 0 || !strings.Contains(out, `"sourceStatus":"unavailable"`) {
		t.Fatal("missing interpreter erased inventory", code, out)
	}
	code, out = memoryTestCall("setup", "--all", "--preview", "--json", "--directory", directory, "--config", config, "--source-root", parent)
	checkRows(out)
	if code == 0 || !strings.Contains(out, `"sourceStatus":"unavailable"`) {
		t.Fatal("broken override fell back", code, out)
	}
	entries, _ := os.ReadDir(parent)
	if len(entries) != 0 {
		t.Fatal("availability staged resources")
	}
}
func TestMemoryPackageUnsupportedPlatform(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		t.Skip("unsupported platform refusal runs on other targets")
	}
	code, out := memoryTestCall("inspect", "--work", "/fictional/WORK.md")
	if code == 0 || !strings.Contains(out, `"completion":"unavailable"`) {
		t.Fatal("unsupported platform accepted")
	}
	if _, ok := memoryCurrentUID(); ok {
		t.Fatal("unsupported metadata accepted")
	}
}

func TestMemoryPackageConfigIndependent(t *testing.T) {
	p := t.TempDir()
	path := filepath.Join(p, "loop.yaml")
	raw := []byte("version: 1\nloop:\n  name: example-loop\n  state_dir: state\n  adapter: process\n  process: {status_command: [fictional-status], resume_command: [fictional-resume]}\n  prompt: Continue the fictional loop.\n")
	memoryTestWrite(t, path, raw)
	t.Setenv("PATH", p)
	t.Setenv("TMPDIR", filepath.Join(p, "unavailable"))
	cfg, err := config.Load(path)
	if err != nil || cfg.Loop.Name != "example-loop" {
		t.Fatal("normal config acquired package/interpreter dependency", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(raw) {
		t.Fatal("config changed")
	}
	if _, err = os.Lstat(filepath.Join(p, "state")); !os.IsNotExist(err) {
		t.Fatal("runtime created")
	}
}
