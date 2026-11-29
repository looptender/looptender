package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

func memoryConfigCall(deps memoryConfigDeps, args ...string) (int, string, string) {
	var out, diagnostic bytes.Buffer
	code := memoryCommandWithConfig(env{ctx: context.Background(), stdout: &out, stderr: &diagnostic}, args, deps)
	return code, out.String(), diagnostic.String()
}
func memoryConfigFixture(t *testing.T) config.CapturedConfig {
	t.Helper()
	dir := t.TempDir()
	return config.CapturedConfig{Complete: true, Config: &config.Config{Loop: config.Loop{Memory: &config.Memory{Version: 1, WorkFile: filepath.Join(dir, "WORK.md"), WorkID: "fictional_scope"}}}, Sources: []config.SourceCapture{{Kind: config.SourceConfig, Path: filepath.Join(dir, "loop.yaml"), SHA256: "fictional-digest", Bytes: 123}}}
}
func memoryConfigTrap(t *testing.T) memoryConfigDeps {
	t.Helper()
	return memoryConfigDeps{platform: "linux", capture: func(string, config.CaptureOptions) (config.CapturedConfig, error) {
		t.Fatal("unexpected capture")
		return config.CapturedConfig{}, nil
	}, bridge: func(context.Context, string, string, []string, int, time.Duration) ([]byte, error) {
		t.Fatal("unexpected execution")
		return nil, nil
	}}
}

func TestMemoryInventoryConfigFlagPresenceAndPlatform(t *testing.T) {
	path := filepath.Join(t.TempDir(), "loop.yaml")
	cases := [][]string{{"inspect", "-c", ""}, {"inspect", "--work", ""}, {"inspect", "-c", path, "--work", ""}, {"inspect", "-c", path, "--previous", ""}, {"inspect", "-c", path, "--context", ""}, {"inspect", "-c", path, "--assignments", ""}, {"inspect", "-c", path, "--capture", ""}, {"inspect", "-c", path, "--prior", ""}, {"inspect", "--context", ""}, {"inspect", "-c", path, "--standard-routes", ""}, {"brief", "-c", path}, {"inspect", "--work", path, "--standard-routes", ""}, {"inspect", "--unknown-private-label", "SECRET"}}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, out, diag := memoryConfigCall(memoryConfigTrap(t), args...)
			if code == exitOK || strings.Contains(out, path) || strings.Contains(out+diag, "SECRET") {
				t.Fatalf("invalid selection: %d %s %s", code, out, diag)
			}
		})
	}
	deps := memoryConfigTrap(t)
	deps.platform = "windows"
	code, out, _ := memoryConfigCall(deps, "inspect", "-c", path)
	if code == exitOK || !strings.Contains(out, "unsupported_platform") {
		t.Fatal("unsupported platform did not refuse before capture")
	}
}

func TestMemoryInventoryConfigPinnedSourcesAndWholeBrief(t *testing.T) {
	c := memoryConfigFixture(t)
	previous := filepath.Join(t.TempDir(), "HANDOFF.md")
	c.Config.Loop.Memory.PreviousFile = &previous
	selected := filepath.Join(t.TempDir(), "original", "loop.yaml")
	standard := filepath.Join(t.TempDir(), "standard.yaml")
	calls := 0
	deps := memoryConfigTrap(t)
	deps.capture = func(path string, o config.CaptureOptions) (config.CapturedConfig, error) {
		calls++
		if path != selected || o != (config.CaptureOptions{MaxBytes: config.CaptureMaxBytes, StandardRoutesPath: standard, PrivateNoFollow: true}) {
			t.Fatal("selection/options changed")
		}
		return c, nil
	}
	full := "# Private whole brief\n" + strings.Repeat("fictional obligation\n", 100)
	deps.bridge = func(_ context.Context, source, op string, args []string, n int, d time.Duration) ([]byte, error) {
		want := []string{"brief", "--max-bytes", "262144", "--work", c.Config.Loop.Memory.WorkFile, "--expect-work-id", "fictional_scope", "--previous", previous, "--private"}
		if source != "" || op != "brief" || !reflect.DeepEqual(args, want) || n != 256*1024 || d != 15*time.Second || calls != 1 {
			t.Fatalf("wrong acquisition seam %v", args)
		}
		return []byte(full), nil
	}
	code, out, diag := memoryConfigCall(deps, "brief", "-c", selected, "--standard-routes", standard, "--private")
	if code != exitOK || out != full || diag != "" || calls != 2 {
		t.Fatalf("lost whole brief %d calls%d", code, calls)
	}
}

func TestMemoryInventoryConfigFinalRecapture(t *testing.T) {
	for _, mutation := range []string{"kind", "path", "digest", "bytes", "problem", "order", "incomplete", "binding", "previous", "config_nil", "memory_nil", "capture_error"} {
		t.Run(mutation, func(t *testing.T) {
			before := memoryConfigFixture(t)
			before.Sources = append(before.Sources, config.SourceCapture{Kind: config.SourceFallbacks, Path: "fictional-other", SHA256: "other", Bytes: 12})
			after := before
			after.Sources = append([]config.SourceCapture(nil), before.Sources...)
			copied := *before.Config
			m := *before.Config.Loop.Memory
			copied.Loop.Memory = &m
			after.Config = &copied
			switch mutation {
			case "kind":
				after.Sources[0].Kind = config.SourceStandardRoutes
			case "path":
				after.Sources[0].Path = "another"
			case "digest":
				after.Sources[0].SHA256 = "changed"
			case "bytes":
				after.Sources[0].Bytes++
			case "problem":
				after.Sources[0].Problem = "unavailable"
			case "order":
				after.Sources[0], after.Sources[1] = after.Sources[1], after.Sources[0]
			case "incomplete":
				after.Complete = false
			case "binding":
				m.WorkID = "different_register"
			case "previous":
				p := filepath.Join(t.TempDir(), "other.md")
				m.PreviousFile = &p
			case "config_nil":
				after.Config = nil
			case "memory_nil":
				after.Config.Loop.Memory = nil
			}
			calls := 0
			deps := memoryConfigTrap(t)
			deps.capture = func(string, config.CaptureOptions) (config.CapturedConfig, error) {
				calls++
				if calls == 1 {
					return before, nil
				}
				if mutation == "capture_error" {
					return after, errors.New("private capture detail")
				}
				return after, nil
			}
			deps.bridge = func(context.Context, string, string, []string, int, time.Duration) ([]byte, error) {
				return []byte("PRIVATE CONTENT MUST BE WITHHELD"), nil
			}
			code, out, diag := memoryConfigCall(deps, "inspect", "-c", before.Sources[0].Path)
			if code == exitOK || !strings.Contains(out, "config_sources_changed") || strings.Contains(out+diag, "PRIVATE") || strings.Contains(out+diag, "private capture") || calls != 2 {
				t.Fatalf("drift escaped %d %s %s", code, out, diag)
			}
		})
	}
}

func TestMemoryInventoryConfigUnavailableAndBudget(t *testing.T) {
	for _, mode := range []string{"missing", "incomplete", "invalid", "error", "bridge", "overflow", "empty"} {
		t.Run(mode, func(t *testing.T) {
			c := memoryConfigFixture(t)
			deps := memoryConfigTrap(t)
			calls := 0
			switch mode {
			case "missing":
				c.Config.Loop.Memory = nil
			case "incomplete":
				c.Complete = false
			case "invalid":
				c.Config.Loop.Memory.WorkFile = "relative"
			}
			deps.capture = func(string, config.CaptureOptions) (config.CapturedConfig, error) {
				calls++
				if mode == "error" {
					return c, errors.New("SECRET")
				}
				return c, nil
			}
			deps.bridge = func(context.Context, string, string, []string, int, time.Duration) ([]byte, error) {
				if mode == "bridge" {
					return nil, errors.New("SECRET")
				}
				if mode == "overflow" {
					return bytes.Repeat([]byte("X"), 2049), nil
				}
				if mode == "empty" {
					return nil, nil
				}
				t.Fatal("invalid capture executed")
				return nil, nil
			}
			code, out, diag := memoryConfigCall(deps, "inspect", "-c", c.Sources[0].Path, "--max-bytes", "2048")
			if code == exitOK || !strings.Contains(out, "cannot_assess") || strings.Contains(out+diag, "SECRET") || strings.Contains(out, c.Sources[0].Path) || len(out) > 2048 {
				t.Fatal("unavailable result leaked or succeeded", out)
			}
			if mode == "missing" || mode == "incomplete" || mode == "invalid" || mode == "error" {
				if calls != 1 {
					t.Fatal("unexpected recapture")
				}
			}
		})
	}
	deps := memoryConfigTrap(t)
	code, out, _ := memoryConfigCall(deps, "inspect", "-c", "", "--max-bytes", "1")
	if code == exitOK || out != "" {
		t.Fatal("unavailable response exceeded budget")
	}
}

func TestMemoryInventoryConfigDefaultsAndDirectCompatibility(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	deps := memoryConfigTrap(t)
	c := memoryConfigFixture(t)
	paths := []string{}
	deps.capture = func(path string, _ config.CaptureOptions) (config.CapturedConfig, error) {
		paths = append(paths, path)
		return c, nil
	}
	deps.bridge = func(_ context.Context, _, _ string, args []string, _ int, _ time.Duration) ([]byte, error) {
		// Default selection must not run again after execution.
		if err := os.WriteFile(config.LegacyFileName, []byte("other fictional file"), 0600); err != nil {
			t.Fatal(err)
		}
		return []byte("complete\n"), nil
	}
	if err := os.WriteFile(config.FileName, []byte("fictional"), 0600); err != nil {
		t.Fatal(err)
	}
	code, _, _ := memoryConfigCall(deps, "inspect")
	// t.Chdir can use a system temporary alias; Abs uses that original CWD spelling.
	cwd, _ := os.Getwd()
	want := filepath.Join(cwd, config.FileName)
	if code != exitOK || !reflect.DeepEqual(paths, []string{want, want}) {
		t.Fatalf("default selection repeated %d %v", code, paths)
	}
	code, _, _ = memoryConfigCall(memoryConfigTrap(t), "inspect")
	if code == exitOK {
		t.Fatal("ambiguous default admitted")
	}
	// Explicit override remains allowed with both default names present.
	paths = nil
	code, _, _ = memoryConfigCall(deps, "inspect", "-c", config.FileName)
	if code != exitOK || len(paths) != 2 {
		t.Fatal("explicit selection lost")
	}
	// Explicit WORK remains independent of config and carries no expected-ID.
	deps = memoryConfigTrap(t)
	work := filepath.Join(dir, "WORK.md")
	deps.bridge = func(_ context.Context, _, _ string, args []string, _ int, _ time.Duration) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), "expect-work-id") {
			t.Fatal("explicit-work compatibility changed")
		}
		return []byte("direct\n"), nil
	}
	code, out, _ := memoryConfigCall(deps, "inspect", "--work", work)
	if code != exitOK || out != "direct\n" {
		t.Fatal("direct mode changed")
	}
}

type memoryConfigShortWriter struct{ calls int }

func (w *memoryConfigShortWriter) Write(p []byte) (int, error) {
	w.calls++
	return len(p) / 2, io.ErrShortWrite
}
func TestMemoryInventoryConfigShortOutputNeverRetries(t *testing.T) {
	c := memoryConfigFixture(t)
	deps := memoryConfigTrap(t)
	deps.capture = func(string, config.CaptureOptions) (config.CapturedConfig, error) { return c, nil }
	deps.bridge = func(context.Context, string, string, []string, int, time.Duration) ([]byte, error) {
		return []byte("whole fictional output"), nil
	}
	w := &memoryConfigShortWriter{}
	var diagnostic bytes.Buffer
	code := memoryCommandWithConfig(env{ctx: context.Background(), stdout: w, stderr: &diagnostic}, []string{"inspect", "-c", c.Sources[0].Path}, deps)
	if code == exitOK || w.calls != 1 {
		t.Fatal("short output succeeded or retried")
	}
}

func TestMemoryInventoryConfigNativeAcquisition(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("strict config execution unsupported; pure parsing and refusal tested separately")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "loop.yaml")
	raw := []byte("version: 1\nloop:\n  name: fictional\n  state_dir: state\n  adapter: bb\n  bb: {thread: thr_example123}\n  prompt: Fictional prompt.\n  memory: {version: 1, work_file: WORK.md, work_id: fictional_scope}\n")
	memoryTestWrite(t, path, raw)
	deps := memoryConfigDependencies()
	calls := 0
	deps.bridge = func(_ context.Context, _, _ string, args []string, _ int, _ time.Duration) ([]byte, error) {
		calls++
		if !strings.Contains(strings.Join(args, " "), filepath.Join(dir, "WORK.md")) {
			t.Fatal("wrong relative resolution")
		}
		return []byte("fictional report\n"), nil
	}
	if code, _, _ := memoryConfigCall(deps, "inspect", "-c", path); code != exitOK || calls != 1 {
		t.Fatal("regular config unavailable")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := memoryConfigCall(deps, "inspect", "-c", path); code == exitOK || calls != 1 {
		t.Fatal("public config admitted")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias.yaml")
	if err := os.Symlink(path, alias); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := memoryConfigCall(deps, "inspect", "-c", alias); code == exitOK || calls != 1 {
		t.Fatal("final symlink admitted")
	}
	saved, _ := os.ReadFile(path)
	if !bytes.Equal(saved, raw) {
		t.Fatal("config changed")
	}
	if _, err := os.Stat(filepath.Join(dir, "WORK.md")); !os.IsNotExist(err) {
		t.Fatal("Go acquired or created WORK")
	}
}

func TestMemoryInventoryConfigCanonicalPackagedAndSourceIdentity(t *testing.T) {
	memorySupported(t)
	if _, err := memoryPython(); err != nil {
		t.Skip("Python 3.9+ required for canonical fixture")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "loop.yaml")
	wp := filepath.Join(dir, "WORK.md")
	work := map[string]any{"version": 1, "id": "fictional_scope", "revision": 1, "binding": nil, "assignmentRecord": nil, "assignmentRevision": nil, "scopeComplete": false, "workSources": []any{}, "authoritySources": []any{}, "items": []any{}}
	raw := append(append([]byte("# Fictional\n\n```looptender-work\n"), memoryTestJSON(t, work)...), []byte("\n```\n")...)
	memoryTestWrite(t, wp, raw)
	configRaw := []byte("version: 1\nloop:\n  name: fictional\n  state_dir: state\n  adapter: bb\n  bb: {thread: thr_example123}\n  prompt: Fictional prompt.\n  memory: {version: 1, work_file: WORK.md, work_id: fictional_scope}\n")
	memoryTestWrite(t, path, configRaw)
	for _, source := range []string{"", root} {
		for _, op := range []string{"inspect", "brief"} {
			args := []string{op, "-c", path}
			if source != "" {
				args = append(args, "--source-root", source)
			}
			if op == "brief" {
				args = append(args, "--private")
			}
			code, out, diag := memoryConfigCall(memoryConfigDependencies(), args...)
			if code != exitOK || !strings.Contains(out, "empty_declared_inventory") || diag != "" {
				t.Fatalf("canonical %s %s: %d %s %s", source, op, code, out, diag)
			}
			if op == "inspect" && (strings.Contains(out, "fictional_scope") || strings.Contains(out, dir)) {
				t.Fatal("public identity leaked")
			}
			if op == "brief" && !strings.Contains(out, "fictional_scope") {
				t.Fatal("private full header omitted")
			}
			memoryTestWrite(t, path, bytes.Replace(configRaw, []byte("work_id: fictional_scope"), []byte("work_id: other_scope"), 1))
			code, out, diag = memoryConfigCall(memoryConfigDependencies(), args...)
			if code == exitOK || !strings.Contains(out, "memory_execution_unavailable") || strings.Contains(out+diag, dir) || strings.Contains(out+diag, "other_scope") {
				t.Fatalf("identity mismatch admitted/leaked %d %s %s", code, out, diag)
			}
			memoryTestWrite(t, path, configRaw)
		}
	}
	saved, _ := os.ReadFile(wp)
	if !bytes.Equal(saved, raw) {
		t.Fatal("WORK changed")
	}
	saved, _ = os.ReadFile(path)
	if !bytes.Equal(saved, configRaw) {
		t.Fatal("configuration changed")
	}
}

func TestMemoryInventoryConfigAliasDefaultAndStandardUnknown(t *testing.T) {
	memorySupported(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	raw := []byte("version: 1\nloop:\n  name: fictional\n  state_dir: state\n  adapter: bb\n  bb: {thread: thr_example123}\n  prompt: Fictional prompt.\n  memory: {version: 1, work_file: WORK.md, work_id: fictional_scope}\n")
	memoryTestWrite(t, filepath.Join(dir, config.LegacyFileName), raw)
	if err := os.Symlink(config.LegacyFileName, config.FileName); err != nil {
		t.Fatal(err)
	}
	deps := memoryConfigDependencies()
	calls := 0
	deps.bridge = func(context.Context, string, string, []string, int, time.Duration) ([]byte, error) {
		calls++
		return []byte("fictional result\n"), nil
	}
	code, _, _ := memoryConfigCall(deps, "inspect")
	if code != exitOK || calls != 1 {
		t.Fatal("same-file default did not select regular spelling")
	}
	// Explicit alias is still rejected by strict acquisition.
	code, _, _ = memoryConfigCall(deps, "inspect", "-c", config.FileName)
	if code == exitOK || calls != 1 {
		t.Fatal("explicit final alias admitted")
	}
	memoryTestWrite(t, filepath.Join(dir, config.LegacyFileName), append(raw, []byte("  routes: standard\n")...))
	code, out, _ := memoryConfigCall(deps, "inspect", "-c", config.LegacyFileName)
	if code == exitOK || calls != 1 || !strings.Contains(out, "config_sources_unavailable") {
		t.Fatal("missing standard selector used ambient data", out)
	}
	code, out, _ = memoryConfigCall(deps, "inspect", "-c", config.LegacyFileName, "--standard-routes", filepath.Join(dir, "missing-routes.yaml"))
	if code == exitOK || calls != 1 || !strings.Contains(out, "config_sources_unavailable") {
		t.Fatal("missing standard source became complete", out)
	}
}

func TestMemoryInventoryConfigHelpDoesNotAcquire(t *testing.T) {
	code, out, diag := memoryConfigCall(memoryConfigTrap(t), "inspect", "--help")
	if code != exitUsage || out != "" || !strings.Contains(diag, "-c string") || !strings.Contains(diag, "-work string") {
		t.Fatal("help lost selectors or acquired", code, out, diag)
	}
}
