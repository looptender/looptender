package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/snapshot"
)

func newMemorySetupFixture(t *testing.T) setupFixture {
	t.Helper()
	f := newSetupFixture(t)
	if e := os.Chmod(f.root, 0700); e != nil {
		t.Fatal(e)
	}
	return f
}
func memoryInitNative(t *testing.T) {
	t.Helper()
	if !memoryPlatformSupported(runtime.GOOS) {
		t.Skip("native private creation unavailable")
	}
}
func memoryInitArgs(f setupFixture) []string {
	return []string{"--memory-work", filepath.Join(f.root, "unread-work.md"), "--memory-work-id", "ExampleWork", "--memory-previous", filepath.Join(f.root, "unread-checkpoint.json")}
}
func TestInitMemoryCreateReportsAndBytes(t *testing.T) {
	memoryInitNative(t)
	for _, adapter := range []string{"bb", "claude", "codex", "cursor", "antigravity", "sessionpipe"} {
		for _, asJSON := range []bool{false, true} {
			t.Run(adapter+map[bool]string{false: "Text", true: "JSON"}[asJSON], func(t *testing.T) {
				f := newMemorySetupFixture(t)
				args := append(f.args(), "--agent", adapter)
				if adapter == "bb" {
					args = append(args, "--thread", "thr_example_memory", "--provider", "codex")
				}
				if adapter == "sessionpipe" {
					args = []string{"--non-interactive", "--name", "example-loop", "--agent", "sessionpipe", "--directory", f.destination, "--session", "codex:example-session"}
				}
				args = append(args, memoryInitArgs(f)...)
				if asJSON {
					args = append(args, "--json")
				}
				for _, preview := range []bool{true, false} {
					run := append([]string{}, args...)
					if preview {
						run = append(run, "--dry-run")
					}
					code, out, stderr := f.run(t, run, "")
					if code != 0 {
						t.Fatalf("preview=%v: %d %s", preview, code, stderr)
					}
					if strings.Contains(out, filepath.Join(f.root, "unread-work.md")) || strings.Contains(out, "ExampleWork") {
						t.Fatal("resource declaration leaked")
					}
					if asJSON {
						var r map[string]json.RawMessage
						if json.Unmarshal([]byte(out), &r) != nil {
							t.Fatal(out)
						}
						var m initMemoryReport
						if json.Unmarshal(r["memory"], &m) != nil || m.Binding != "declared" || m.Coverage != "incomplete" || m.Execution != "not_checked" {
							t.Fatal("memory report", out)
						}
						want := memoryInitReport(initOptions{directory: f.destination, memory: &config.Memory{}}, runtime.GOOS)
						if !reflect.DeepEqual(m, want) {
							t.Fatal("argv mismatch")
						}
						if adapter == "sessionpipe" {
							var next []string
							if json.Unmarshal(r["next"], &next) != nil || len(next) != 3 || string(r["observed"]) != "true" || len(r["sinkCommand"]) == 0 {
								t.Fatal("observed shape")
							}
						} else {
							var next initNextCommands
							if json.Unmarshal(r["next"], &next) != nil || len(next.Doctor) == 0 {
								t.Fatal("ordinary next shape")
							}
						}
					} else if !strings.Contains(out, "Memory: binding declared") || !strings.Contains(out, "--private") {
						t.Fatal("text missing memory guidance")
					}
					if preview {
						if _, e := os.Stat(f.destination); !os.IsNotExist(e) {
							t.Fatal("preview wrote destination")
						}
					}
				}
				cfg, e := config.Load(filepath.Join(f.destination, config.FileName))
				if e != nil || cfg.Loop.Memory == nil || cfg.Loop.Memory.WorkID != "ExampleWork" {
					t.Fatal("binding", e)
				}
				if _, e = os.Stat(filepath.Join(f.root, "unread-work.md")); !os.IsNotExist(e) {
					t.Fatal("created WORK")
				}
				if _, e = os.Stat(filepath.Join(f.destination, "state")); !os.IsNotExist(e) {
					t.Fatal("created runtime state")
				}
				if adapter != "sessionpipe" {
					raw, e := os.ReadFile(filepath.Join(f.destination, "prompt.md"))
					if e != nil {
						t.Fatal(e)
					}
					r, e := prompt.LoadPolicyRecord(filepath.Join(f.destination, "prompt.md"))
					if e != nil || r == nil || r.SHA256 != fmtDigest(raw) {
						t.Fatal("policy bytes", e)
					}
				}
			})
		}
	}
}
func fmtDigest(b []byte) string {
	const hex = "0123456789abcdef"
	sum := sha256.Sum256(b)
	out := make([]byte, 64)
	for i, v := range sum {
		out[2*i] = hex[v>>4]
		out[2*i+1] = hex[v&15]
	}
	return string(out)
}
func TestInitMemoryCreateWithGoalAndFallback(t *testing.T) {
	memoryInitNative(t)
	f := newMemorySetupFixture(t)
	task := "Fictional task.\nPreserve bytes.\n"
	src := filepath.Join(f.root, "input.txt")
	if os.WriteFile(src, []byte(task), 0600) != nil {
		t.Fatal("task fixture")
	}
	args := append(f.args(), "--task", "", "--task-file", src, "--with-goal", "--fallback", "claude", "--json")
	args = append(args, memoryInitArgs(f)...)
	code, out, stderr := f.run(t, args, "")
	if code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	r := decodeInitReport(t, out)
	cfg, e := config.Load(r.ConfigPath)
	if e != nil {
		t.Fatal(e)
	}
	goal, e := control.LoadGoal(cfg.Loop.StateDir)
	if e != nil || goal == nil || goal.Summary().Revision != 1 || goal.OwningLoop != "example-loop" || goal.Revisions[0].RecordedAt.IsZero() {
		t.Fatal("canonical goal", e)
	}
	want := filepath.Join(f.destination, "task.md")
	if !reflect.DeepEqual(goal.Revisions[0].Spec.ObjectiveRefs, []string{want}) || !reflect.DeepEqual(goal.Revisions[0].Spec.AcceptanceRefs, []string{want}) {
		t.Fatal("goal refs")
	}
	raw, e := os.ReadFile(want)
	if e != nil || string(raw) != task {
		t.Fatal("task bytes")
	}
	raw, e = os.ReadFile(filepath.Join(f.destination, "prompt.md"))
	if e != nil || string(raw) != initGoalPrompt(r.ConfigPath) {
		t.Fatal("scaffold bytes")
	}
	if cfg.FallbackSet == nil || len(cfg.FallbackSet.Candidates) != 1 {
		t.Fatal("fallback missing")
	}
	for _, n := range []string{"control.json", "state.json", "sends.json"} {
		if _, e = os.Stat(filepath.Join(cfg.Loop.StateDir, n)); !os.IsNotExist(e) {
			t.Fatal("unexpected runtime", n)
		}
	}
	// Default canonical revision path must still work on the created goal.
	updated, e := control.WriteGoal(cfg.Loop.StateDir, cfg.Loop.Name, "", goal.Revisions[0].Spec, goal.ID, 1)
	if e != nil || updated.ID != goal.ID || updated.Summary().Revision != 2 {
		t.Fatal("default revision", e)
	}
}
func TestInitMemoryCreateAdmission(t *testing.T) {
	// sessionpipe never accepts --display-name, --succeeds, or decisions flags with memory.
	for _, option := range []string{"--display-name", "--succeeds", "--decisions-record"} {
		for _, value := range []string{"", "fictional-private-value"} {
			for _, preview := range []bool{false, true} {
				f := newMemorySetupFixture(t)
				args := []string{"--non-interactive", "--name", "example-loop", "--agent", "sessionpipe", "--directory", f.destination, "--session", "codex:example-session", option, value, "--memory-work", ""}
				if preview {
					args = append(args, "--dry-run")
				}
				code, _, stderr := f.run(t, args, "")
				if code == 0 || !strings.Contains(stderr, "sessionpipe") || strings.Contains(stderr, "fictional-private-value") {
					t.Fatal("sessionpipe presence admission", code, stderr)
				}
				if _, e := os.Stat(filepath.Dir(f.destination)); !os.IsNotExist(e) {
					t.Fatal("refusal wrote")
				}
			}
		}
	}
	for _, flags := range [][]string{{"--memory-work", ""}, {"--memory-work-id", "Example"}, {"--memory-previous", ""}, {"--memory-work", "relative", "--memory-work-id", "Example"}, {"--memory-work", "/example/work", "--memory-work-id", "bad id"}, {"--memory-work", "/example/work", "--memory-work-id", "Example", "--memory-previous", ""}, {"--no-memory"}, {"--no-memory", "--succeeds", "/example/old.yaml", "--memory-work", "/example/work", "--memory-work-id", "Example"}} {
		f := newMemorySetupFixture(t)
		code, _, _ := f.run(t, append(f.args(), flags...), "")
		if code == 0 {
			t.Fatal("accepted invalid flags", flags)
		}
		if _, e := os.Stat(f.destination); !os.IsNotExist(e) {
			t.Fatal("wrote")
		}
	}
	o := initOptions{memoryWork: "/example/work", memoryID: "Example"}
	if initMemoryAdmission(&o, map[string]bool{"memory-work": true, "memory-work-id": true}, "windows") == nil {
		t.Fatal("Windows admitted")
	}
	if initMemoryAdmission(&initOptions{}, map[string]bool{}, "windows") != nil {
		t.Fatal("changed default Windows")
	}
}
func TestInitMemoryCreateDefaultMissingReport(t *testing.T) {
	f := newMemorySetupFixture(t)
	code, out, stderr := f.run(t, append(f.args(), "--display-name", "Example name", "--json"), "")
	if code != 0 {
		t.Fatal(code, stderr)
	}
	r := decodeInitReport(t, out)
	if r.Memory.Binding != "missing" || r.Memory.Commands != nil {
		t.Fatal("invented commands")
	}
	if _, e := os.Stat(filepath.Join(f.destination, "state", "display-name.json")); e != nil {
		t.Fatal("default naming dropped", e)
	}
}

func creationFixture(t *testing.T, goal bool) (*initCreation, map[string][]byte, *control.GoalSpec) {
	t.Helper()
	memoryInitNative(t)
	f := newMemorySetupFixture(t)
	o := initOptions{name: "example-loop", agent: "codex", project: f.project, directory: f.destination, task: "Fictional task", withGoal: goal, nudges: 2, reprompts: 2, probeCap: 2, stall: config.DefaultStallAfter, wake: config.DefaultMinWakeInterval, backoff: config.DefaultBackoff, interval: config.DefaultDaemonInterval}
	files, _, e := planInit(context.Background(), &o, f.lookPath)
	if e != nil {
		t.Fatal(e)
	}
	s, e := planInitCreation(f.destination, files, goal)
	if e != nil {
		t.Fatal(e)
	}
	return s, files, setupGoalSpec(o)
}
func TestInitMemoryCreateRecorderFailures(t *testing.T) {
	for _, which := range []string{"destination", "state", "control", "content", "close", "release", "remove"} {
		t.Run(which, func(t *testing.T) {
			s, files, spec := creationFixture(t, true)
			fired := false
			s.before = func(step snapshot.CreationStep, paths []string) {
				if fired {
					return
				}
				switch which {
				case "destination":
					if step == snapshot.BeforeWrite {
						fired = true
						_ = os.Rename(s.dir, s.dir+"-owned")
						_ = os.Mkdir(s.dir, 0700)
						_ = os.WriteFile(filepath.Join(s.dir, "foreign"), []byte("sentinel"), 0600)
					}
				case "state":
					if step == snapshot.BeforeCreate && len(paths) == 1 && filepath.Base(paths[0]) == "control.lock" {
						fired = true
						p := filepath.Join(s.dir, "state")
						_ = os.Rename(p, p+"-owned")
						_ = os.Mkdir(p, 0700)
						_ = os.WriteFile(filepath.Join(p, "foreign"), []byte("sentinel"), 0600)
					}
				case "control":
					if step == snapshot.BeforePublish && len(paths) == 2 && filepath.Base(paths[1]) == control.GoalName {
						fired = true
						_ = os.WriteFile(filepath.Join(s.dir, "state", "control.json"), []byte(`{"enabled":false}`), 0600)
					}
				case "content":
					if step == snapshot.BeforeCreate && len(paths) == 1 && strings.HasPrefix(filepath.Base(paths[0]), ".wake-policy-") {
						fired = true
						_ = os.WriteFile(filepath.Join(s.dir, "prompt.md"), []byte("replacement"), 0600)
					}
				}
			}
			if which == "close" {
				s.closeFile = func(f *os.File) error { _ = f.Close(); fired = true; return errors.New("private path must not escape") }
			}
			if which == "release" {
				s.release = func(l *lock.Lock) error { _ = l.Release(); fired = true; return errors.New("private release") }
			}
			if which == "remove" {
				s.remove = func(string) error { fired = true; return errors.New("private remove") }
			}
			_, e := writeInitWithCreation(s.dir, files, spec, s)
			if e == nil || !fired || e.Error() != snapshot.ErrCreation.Error() {
				t.Fatal("failure lost", which, e, fired)
			}
			if which == "destination" {
				b, _ := os.ReadFile(filepath.Join(s.dir, "foreign"))
				if string(b) != "sentinel" {
					t.Fatal("foreign destination removed")
				}
			}
			if which == "state" {
				b, _ := os.ReadFile(filepath.Join(s.dir, "state", "foreign"))
				if string(b) != "sentinel" {
					t.Fatal("foreign state removed")
				}
			}
		})
	}
}
func TestInitMemoryCreateStableLinksAndCleanup(t *testing.T) {
	s, files, spec := creationFixture(t, false)
	parent := filepath.Dir(s.dir)
	link := filepath.Join(filepath.Dir(parent), "stable-link")
	if os.Mkdir(parent, 0700) != nil {
		t.Fatal("mkdir")
	}
	if os.Symlink(parent, link) != nil {
		t.Fatal("link")
	}
	linked := filepath.Join(link, filepath.Base(s.dir))
	s, e := planInitCreation(linked, files, false)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = writeInitWithCreation(s.dir, files, spec, s); e != nil {
		t.Fatal(e)
	}
	if e = s.cleanup(); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Lstat(link); e != nil {
		t.Fatal("ancestor link removed")
	}
	if _, e = os.Stat(s.dir); !os.IsNotExist(e) {
		t.Fatal("owned destination retained")
	}
}
func TestInitMemoryCreatePartialAndBounds(t *testing.T) {
	s, _, _ := creationFixture(t, false)
	parents := []string{filepath.Dir(s.dir), s.dir}
	for _, p := range parents {
		if e := s.mkdirPlanned(p); e != nil {
			t.Fatal(e)
		}
	}
	p := filepath.Join(s.dir, config.FileName)
	f, e := snapshot.CreateFileScoped(p, os.O_WRONLY, s)
	if e != nil {
		t.Fatal(e)
	}
	_, _ = f.Write([]byte("partial"))
	_ = f.Close()
	if e = s.cleanup(); e != nil {
		t.Fatal("partial cleanup", e)
	}
	s, _, _ = creationFixture(t, false)
	s.planned[filepath.Join(s.dir, "unexpected")] = false
	if s.finish() == nil {
		t.Fatal("missing set accepted")
	}
	files := map[string][]byte{config.FileName: bytes.Repeat([]byte("x"), initCreationMaxBytes+1)}
	if _, e = planInitCreation(s.dir, files, false); e == nil {
		t.Fatal("unbounded plan")
	}
}

func TestInitMemoryCreateAncestorReplacement(t *testing.T) {
	s, files, spec := creationFixture(t, false)
	parent := filepath.Dir(s.dir)
	if e := os.Mkdir(parent, 0700); e != nil {
		t.Fatal(e)
	}
	link := filepath.Join(filepath.Dir(parent), "ancestor-link")
	if e := os.Symlink(parent, link); e != nil {
		t.Fatal(e)
	}
	s, e := planInitCreation(filepath.Join(link, filepath.Base(s.dir)), files, false)
	if e != nil {
		t.Fatal(e)
	}
	checkout := filepath.Join(filepath.Dir(parent), "other-checkout")
	_ = os.Mkdir(checkout, 0700)
	_ = os.Mkdir(filepath.Join(checkout, ".git"), 0700)
	fired := false
	s.before = func(step snapshot.CreationStep, paths []string) {
		if step == snapshot.BeforeWrite && !fired {
			fired = true
			_ = os.Remove(link)
			_ = os.Symlink(checkout, link)
		}
	}
	if _, e = writeInitWithCreation(s.dir, files, spec, s); e == nil || !fired {
		t.Fatal("changed ancestor admitted")
	}
	rows, e := os.ReadDir(checkout)
	if e != nil || len(rows) != 1 || rows[0].Name() != ".git" {
		t.Fatal("checkout written")
	}
}
func TestInitMemoryCreateInnerWriteGuard(t *testing.T) {
	// Replacing after temp acquisition must stop the first private write, even
	// though a later pre-publication guard would also refuse publication.
	for _, family := range []string{".wake-policy-", ".goal.json-"} {
		t.Run(family, func(t *testing.T) {
			s, files, spec := creationFixture(t, true)
			displaced := ""
			s.before = func(step snapshot.CreationStep, paths []string) {
				if step != snapshot.BeforeWrite || len(paths) != 1 || !strings.HasPrefix(filepath.Base(paths[0]), family) || displaced != "" {
					return
				}
				path := paths[0]
				dir := filepath.Dir(path)
				displaced = dir + "-owned"
				if e := os.Rename(dir, displaced); e != nil {
					t.Fatal(e)
				}
				if e := os.Mkdir(dir, 0700); e != nil {
					t.Fatal(e)
				}
				displaced = filepath.Join(displaced, filepath.Base(path))
			}
			if _, e := writeInitWithCreation(s.dir, files, spec, s); e == nil || displaced == "" {
				t.Fatal("inner replacement missed")
			}
			b, e := os.ReadFile(displaced)
			if e != nil || len(b) != 0 {
				t.Fatal("private bytes written after inner replacement", len(b), e)
			}
		})
	}
}
func TestInitMemoryCreateAcquiredReplacementAndMembership(t *testing.T) {
	for _, which := range []string{"acquired", "extra", "same-count", "large", "unavailable", "public-parent"} {
		t.Run(which, func(t *testing.T) {
			s, files, spec := creationFixture(t, false)
			if which == "public-parent" {
				_ = os.Chmod(filepath.Dir(filepath.Dir(s.dir)), 0755)
				if _, e := planInitCreation(s.dir, files, false); e == nil {
					t.Fatal("public parent accepted")
				}
				return
			}
			if _, e := writeInitWithCreation(s.dir, files, spec, s); e != nil {
				t.Fatal(e)
			}
			var acquiredOffset int64 = -1
			switch which {
			case "acquired":
				// Equal bytes and size do not authorize a foreign acquired inode.
				// Capture its descriptor offset at close: refusal must precede Read.
				p := filepath.Join(filepath.Dir(s.dir), "foreign-file")
				_ = os.WriteFile(p, files[config.FileName], 0600)
				s.closeFile = func(f *os.File) error {
					if f.Name() == p {
						acquiredOffset, _ = f.Seek(0, 1)
					}
					return f.Close()
				}
				originalOpen := s.open
				s.open = func(name string) (*os.File, error) {
					if name == filepath.Join(s.dir, config.FileName) {
						return os.Open(p)
					}
					return originalOpen(name)
				}
			case "extra":
				_ = os.WriteFile(filepath.Join(s.dir, "extra"), []byte("foreign"), 0600)
			case "same-count":
				_ = os.Rename(filepath.Join(s.dir, "prompt.md"), filepath.Join(s.dir, "foreign-name"))
			case "large":
				f, e := os.OpenFile(filepath.Join(s.dir, "prompt.md"), os.O_WRONLY, 0)
				if e != nil {
					t.Fatal(e)
				}
				_ = f.Truncate(initCreationMaxBytes + 1)
				_ = f.Close()
			case "unavailable":
				old := s.stat
				s.stat = func(p string) (os.FileInfo, error) {
					if p == s.dir {
						return nil, errors.New("private stat detail")
					}
					return old(p)
				}
			}
			if e := s.finish(); e == nil {
				t.Fatal("unavailable/substitution accepted")
			}
			if which == "acquired" && acquiredOffset != 0 {
				t.Fatal("appeared descriptor read", acquiredOffset)
			}
			if e := s.cleanup(); e == nil {
				t.Fatal("unknown cleanup proceeded")
			}
		})
	}
}
func TestInitMemoryCreatePlatformRefusal(t *testing.T) {
	if memoryPlatformSupported(runtime.GOOS) {
		o := initOptions{memoryWork: "/example/work", memoryID: "Example"}
		if initMemoryAdmission(&o, map[string]bool{"memory-work": true, "memory-work-id": true}, "windows") == nil {
			t.Fatal("platform admitted")
		}
		return
	}
	f := newMemorySetupFixture(t)
	code, _, _ := f.run(t, append(f.args(), memoryInitArgs(f)...), "")
	if code == 0 {
		t.Fatal("unsupported init created")
	}
	if _, e := os.Stat(f.destination); !os.IsNotExist(e) {
		t.Fatal("wrote destination")
	}
}

func TestInitMemoryCreateCombinationBeforeEffects(t *testing.T) {
	memoryInitNative(t)
	// sessionpipe still refuses display-name and succeeds before writing anything.
	for _, option := range []string{"--display-name", "--succeeds"} {
		for _, value := range []string{"", "Example name"} {
			for _, preview := range []bool{false, true} {
				f := newMemorySetupFixture(t)
				args := []string{"--non-interactive", "--agent", "sessionpipe", "--name", "example-loop", "--directory", f.destination, "--session", "codex:example-session", option, value}
				args = append(args, memoryInitArgs(f)...)
				if preview {
					args = append(args, "--dry-run")
				}
				code, _, stderr := f.run(t, args, "")
				if code == 0 || !strings.Contains(stderr, "sessionpipe") {
					t.Fatal("sessionpipe combination admitted", code, stderr)
				}
				if _, e := os.Stat(filepath.Dir(f.destination)); !os.IsNotExist(e) {
					t.Fatal("sessionpipe path reachable")
				}
			}
		}
	}

	// Normal init combines --memory-work/--memory-work-id/--memory-previous with --display-name,
	// --decisions-record, --create-decisions-record, and --succeeds, and carries loop.memory forward
	// on --succeeds unless --no-memory declines it.
	f := newMemorySetupFixture(t)
	recordsDir := filepath.Join(f.root, "decisions")
	if err := os.Mkdir(recordsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	decFile := filepath.Join(recordsDir, "example-decisions.md")
	argsA := append(f.args(),
		"--display-name", "Example · COORDINATOR (Claude)",
		"--decisions-record", decFile, "--create-decisions-record",
		"--with-goal", "--json",
	)
	argsA = append(argsA, memoryInitArgs(f)...)
	code, out, stderr := f.run(t, argsA, "")
	if code != 0 {
		t.Fatalf("init A failed: %d %s", code, stderr)
	}
	rA := decodeInitReport(t, out)
	if rA.Memory.Binding != "declared" || rA.Memory.Source != "" || rA.Memory.From != "" {
		t.Fatalf("report A memory = %+v", rA.Memory)
	}
	cfgA, err := config.Load(rA.ConfigPath)
	if err != nil || cfgA.Loop.Memory == nil || cfgA.Loop.Memory.WorkID != "ExampleWork" {
		t.Fatalf("cfgA memory = %+v %v", cfgA, err)
	}
	if n := namingOf(cfgA.Loop, ""); n.DisplayName != "Example · COORDINATOR (Claude)" || n.NameSource != "set" {
		t.Fatalf("cfgA naming = %+v", n)
	}
	if dr, err := control.LoadDecisionsRecord(cfgA.Loop.StateDir); err != nil || dr == nil || dr.Path != decFile {
		t.Fatalf("cfgA decisions = %+v %v", dr, err)
	}

	// B succeeds A without passing --memory-work: carries over loop.memory and decisions record.
	destB := filepath.Join(f.root, "private-b", "example-b")
	argsB := []string{
		"--non-interactive", "--name", "example-b", "--display-name", "Example · COORDINATOR (Antigravity)",
		"--agent", "codex", "--project", f.project, "--directory", destB,
		"--task", "Continue the fictional example task.", "--succeeds", rA.ConfigPath, "--json",
	}
	code, out, stderr = f.run(t, argsB, "")
	if code != 0 {
		t.Fatalf("init B failed: %d %s", code, stderr)
	}
	if strings.Contains(out, filepath.Join(f.root, "unread-work.md")) || strings.Contains(out, "ExampleWork") {
		t.Fatalf("inherited memory leaked private details: %s", out)
	}
	rB := decodeInitReport(t, out)
	if rB.Memory.Binding != "declared" || rB.Memory.Source != "inherited" || rB.Memory.From != "example-loop" {
		t.Fatalf("report B memory = %+v", rB.Memory)
	}
	cfgB, err := config.Load(rB.ConfigPath)
	if err != nil || cfgB.Loop.Memory == nil || cfgB.Loop.Memory.WorkID != "ExampleWork" || cfgB.Loop.Memory.WorkFile != cfgA.Loop.Memory.WorkFile || cfgB.Loop.Memory.PreviousFile == nil || *cfgB.Loop.Memory.PreviousFile != *cfgA.Loop.Memory.PreviousFile {
		t.Fatalf("cfgB inherited memory = %+v %v", cfgB.Loop.Memory, err)
	}
	if n := namingOf(cfgB.Loop, ""); n.DisplayName != "Example · COORDINATOR (Antigravity)" || n.NameSource != "set" {
		t.Fatalf("cfgB naming = %+v", n)
	}
	if s, err := control.LoadSuccession(cfgB.Loop.StateDir); err != nil || s == nil || s.From.Loop != "example-loop" {
		t.Fatalf("cfgB succession = %+v %v", s, err)
	}
	if dr, err := control.LoadDecisionsRecord(cfgB.Loop.StateDir); err != nil || dr == nil || dr.Path != decFile {
		t.Fatalf("cfgB inherited decisions = %+v %v", dr, err)
	}

	// C succeeds B with --no-memory: declines inherited loop.memory.
	destC := filepath.Join(f.root, "private-c", "example-c")
	argsC := []string{
		"--non-interactive", "--name", "example-c", "--agent", "codex", "--project", f.project, "--directory", destC,
		"--task", "Continue without memory.", "--succeeds", rB.ConfigPath, "--no-memory", "--json",
	}
	code, out, stderr = f.run(t, argsC, "")
	if code != 0 {
		t.Fatalf("init C failed: %d %s", code, stderr)
	}
	rC := decodeInitReport(t, out)
	if rC.Memory.Binding != "missing" || rC.Memory.Commands != nil {
		t.Fatalf("report C memory = %+v", rC.Memory)
	}
	cfgC, err := config.Load(rC.ConfigPath)
	if err != nil || cfgC.Loop.Memory != nil {
		t.Fatalf("cfgC memory should be nil: %+v %v", cfgC.Loop.Memory, err)
	}

	// D succeeds C while explicitly combining --succeeds + --memory-work + --display-name + --decisions-record.
	destD := filepath.Join(f.root, "private-d", "example-d")
	otherWork := filepath.Join(f.root, "other-work.md")
	argsD := []string{
		"--non-interactive", "--name", "example-d", "--display-name", "Example · Replaced",
		"--agent", "codex", "--project", f.project, "--directory", destD,
		"--task", "Continue with new memory.", "--succeeds", rC.ConfigPath,
		"--decisions-record", decFile,
		"--memory-work", otherWork, "--memory-work-id", "ReplacedWork",
	}
	code, out, stderr = f.run(t, argsD, "")
	if code != 0 {
		t.Fatalf("init D failed: %d %s", code, stderr)
	}
	cfgD, err := config.Load(filepath.Join(destD, config.FileName))
	if err != nil || cfgD.Loop.Memory == nil || cfgD.Loop.Memory.WorkID != "ReplacedWork" || cfgD.Loop.Memory.WorkFile != otherWork {
		t.Fatalf("cfgD memory = %+v %v", cfgD.Loop.Memory, err)
	}
	if !strings.Contains(out, "state/"+control.DecisionsRecordFileName) {
		t.Fatalf("init D output missing decisions-record reference location: %s", out)
	}
}
func TestInitMemoryCreatePlanMutationRefusesBeforeReserve(t *testing.T) {
	s, files, spec := creationFixture(t, false)
	files[config.FileName] = append(files[config.FileName], []byte("\n# changed")...)
	if _, e := writeInitWithCreation(s.dir, files, spec, s); e == nil {
		t.Fatal("plan mutation accepted")
	}
	if _, e := os.Stat(filepath.Dir(s.dir)); !os.IsNotExist(e) {
		t.Fatal("mutation created parent")
	}
}

func TestInitMemoryCreateGoalAdapters(t *testing.T) {
	memoryInitNative(t)
	for _, adapter := range []string{"bb", "claude", "cursor", "antigravity"} {
		t.Run(adapter, func(t *testing.T) {
			f := newMemorySetupFixture(t)
			args := append(f.args(), "--agent", adapter, "--with-goal", "--json")
			if adapter == "bb" {
				args = append(args, "--thread", "thr_example_memory", "--provider", "codex")
			}
			args = append(args, memoryInitArgs(f)...)
			code, out, stderr := f.run(t, args, "")
			if code != 0 {
				t.Fatal(code, stderr)
			}
			r := decodeInitReport(t, out)
			g, e := control.LoadGoal(r.StateDir)
			if e != nil || g == nil || r.Goal == nil || r.Goal.Record == nil || g.Summary() != *r.Goal.Record {
				t.Fatal("goal/report parity", e)
			}
			raw, e := os.ReadFile(r.TaskPath)
			if e != nil || string(raw) != "Complete and verify the fictional example task." {
				t.Fatal("task parity")
			}
		})
	}
}
func TestInitMemoryCreateInputBounds(t *testing.T) {
	valid := map[string]bool{"memory-work": true, "memory-work-id": true}
	for _, path := range []string{"", "relative", "/example/\x00x", "/example/\nx", "/example/\rx", "/" + strings.Repeat("é", 2048), "/example/" + string([]byte{255})} {
		o := initOptions{memoryWork: path, memoryID: "Example"}
		if initMemoryAdmission(&o, valid, "darwin") == nil {
			t.Fatal("invalid resource admitted")
		}
	}
	o := initOptions{memoryWork: "/example/café 项目/WORK.md", memoryID: "Example", memoryPrevious: "/example/checkpoint.json"}
	if initMemoryAdmission(&o, map[string]bool{"memory-work": true, "memory-work-id": true, "memory-previous": true}, "darwin") != nil {
		t.Fatal("unicode absolute rejected")
	}
	if o.memory.WorkFile != o.memoryWork || *o.memory.PreviousFile != o.memoryPrevious {
		t.Fatal("resource transformed")
	}
	for _, path := range []string{"/" + strings.Repeat("x/", initCreationMaxDepth+1), "/" + strings.Repeat("x", 4096)} {
		if _, _, _, e := initCreationPath(path); e == nil {
			t.Fatal("unbounded ancestor traversal")
		}
	}
}

func TestInitMemoryCreateRelativeLinkTarget(t *testing.T) {
	memoryInitNative(t)
	f := newMemorySetupFixture(t)
	other := filepath.Join(f.root, "other")
	if e := os.MkdirAll(filepath.Join(other, "child"), 0700); e != nil {
		t.Fatal(e)
	}
	for _, p := range []string{filepath.Join(other, "safe"), filepath.Join(f.root, "safe")} {
		if e := os.Mkdir(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.Symlink(filepath.Join(other, "child"), filepath.Join(f.root, "route")); e != nil {
		t.Fatal(e)
	}
	alias := filepath.Join(f.root, "alias")
	if e := os.Symlink("route/../safe", alias); e != nil {
		t.Fatal(e)
	}
	target, e := filepath.EvalSymlinks(alias)
	if e != nil {
		t.Fatal(e)
	}
	s, e := planInitCreation(filepath.Join(alias, "new-loop"), map[string][]byte{config.FileName: []byte("fictional")}, false)
	if e != nil || s.dir != filepath.Join(target, "new-loop") {
		t.Fatal("link target was lexically reinterpreted", e)
	}
	if _, e = writeInitWithCreation(s.dir, map[string][]byte{config.FileName: []byte("fictional")}, nil, s); e != nil {
		t.Fatal(e)
	}
	if e = s.cleanup(); e != nil {
		t.Fatal(e)
	}
}

func TestInitMemoryCreateCommandFaults(t *testing.T) {
	memoryInitNative(t)
	for _, asJSON := range []bool{false, true} {
		for _, fault := range []string{"close", "release", "cleanup"} {
			t.Run(fault+map[bool]string{false: "Text", true: "JSON"}[asJSON], func(t *testing.T) {
				f := newMemorySetupFixture(t)
				args := append(f.args(), "--with-goal")
				args = append(args, memoryInitArgs(f)...)
				if asJSON {
					args = append(args, "--json")
				}
				var out, stderr bytes.Buffer
				fired := false
				configure := func(s *initCreation) {
					switch fault {
					case "close":
						s.closeFile = func(file *os.File) error {
							fired = true
							_ = file.Close()
							return errors.New("private underlying detail")
						}
					case "release":
						s.release = func(l *lock.Lock) error {
							fired = true
							_ = l.Release()
							return errors.New("private underlying detail")
						}
					case "cleanup":
						s.remove = func(string) error { fired = true; return errors.New("private underlying detail") }
					}
				}
				code := setupLoopWithCreation(env{context.Background(), &out, &stderr}, args, strings.NewReader(""), f.lookPath, configure)
				if code != exitFailed || !fired {
					t.Fatal("command failed to propagate", code, fired, stderr.String())
				}
				if strings.Contains(out.String(), "Created private setup") || strings.Contains(out.String(), "Setup leaves supervision disabled") || strings.Contains(stderr.String(), "private underlying detail") {
					t.Fatal("false success/unsafe diagnostic")
				}
				if !strings.Contains(stderr.String(), "this invocation did not enable or start supervision") {
					t.Fatal("missing invocation outcome")
				}
				if asJSON && out.Len() != 0 {
					t.Fatal("partial success JSON")
				}
			})
		}
	}
}
