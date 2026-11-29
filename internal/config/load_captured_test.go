package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/looptender/looptender/internal/textfile"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestCapturedConfigOrdinaryParity(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		t.Run(fmt.Sprint(fallback), func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "loop.yaml")
			body := valid
			if fallback {
				body += "  fallbacks: fallbacks.yaml\n"
				if err := os.WriteFile(filepath.Join(dir, "fallbacks.yaml"), []byte(validFallbacks), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			ordinary, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			got, err := LoadCaptured(path, CaptureOptions{})
			if err != nil || !got.Complete || got.Config == nil {
				t.Fatalf("capture: %+v %v", got, err)
			}
			ordinary.readAt = got.Config.readAt
			if !reflect.DeepEqual(ordinary, got.Config) {
				t.Fatal("ordinary loader semantics changed")
			}
			if got.Sources[0].SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(body))) {
				t.Fatal("capture did not hash parsed bytes")
			}
		})
	}
}

func TestCapturedConfigNoSecondRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent.yaml")
	calls := 0
	got, err := loadCaptured(path, CaptureOptions{}, func(_ SourceKind, p string, n int64) ([]byte, error) {
		calls++
		if p != path {
			t.Fatal("unexpected source")
		}
		return []byte(valid), nil
	})
	if err != nil || !got.Complete || got.Config == nil || calls != 1 {
		t.Fatalf("reread or lost capture: %d %v", calls, err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("negative control unexpectedly loaded absent file")
	}
}

func TestCapturedConfigStandardMissing(t *testing.T) {
	path := loopFile(t, "  adapter: bb\n  bb: {thread: thr_example123}\n  routes: standard\n")
	routes := writeRoutes(t, "")
	ordinary, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := LoadCaptured(path, CaptureOptions{StandardRoutesPath: routes})
	if err != nil || got.Config == nil || got.Complete || len(got.Sources) != 2 {
		t.Fatalf("missing standard list: %+v %v", got, err)
	}
	if !reflect.DeepEqual(got.Config.RouteList, ordinary.RouteList) {
		t.Fatalf("normal warning changed: %+v vs %+v", got.Config.RouteList, ordinary.RouteList)
	}
}

func TestCapturedConfigBoundariesAndPrivacy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "private-loop.yaml")
	body := []byte(valid + "# fictional-secret-marker\n")
	limit := int64(len(body))
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadCaptured(path, CaptureOptions{MaxBytes: limit})
	if err != nil || !got.Complete {
		t.Fatalf("exact bound: %v", err)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{dir, "fictional-secret-marker", "thr_example123", got.Sources[0].SHA256} {
		if bytes.Contains(encoded, []byte(private)) {
			t.Fatal("private content serialized")
		}
	}
	got, err = LoadCaptured(path, CaptureOptions{MaxBytes: limit - 1})
	if !errors.Is(err, ErrCaptureUnavailable) || got.Config != nil || got.Complete || got.Sources[0].Problem != "too_large" || got.Sources[0].SHA256 != "" {
		t.Fatal("overflow yielded usable config")
	}
	saved, _ := os.ReadFile(path)
	if !bytes.Equal(saved, body) {
		t.Fatal("capture changed original")
	}
	// Full default admission boundary uses valid padding, not malformed YAML.
	large := append(append([]byte{}, body...), bytes.Repeat([]byte(" "), int(CaptureMaxBytes)-len(body))...)
	if err := os.WriteFile(path, large, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadCaptured(path, CaptureOptions{}); err != nil || !got.Complete {
		t.Fatal("default boundary", err)
	}
	if err := os.WriteFile(path, append(large, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadCaptured(path, CaptureOptions{}); !errors.Is(err, ErrCaptureUnavailable) || got.Config != nil {
		t.Fatal("default overflow", err)
	}
	if _, err := Load(path); err != nil {
		t.Fatal("normal loader gained capture-only size ceiling", err)
	}
	for _, o := range []CaptureOptions{{MaxBytes: -1}, {MaxBytes: CaptureMaxBytes + 1}, {StandardRoutesPath: "relative"}} {
		_, err := loadCaptured(path, o, func(SourceKind, string, int64) ([]byte, error) {
			t.Fatal("invalid options acquired input")
			return nil, nil
		})
		if !errors.Is(err, ErrCaptureOptions) {
			t.Fatal(err)
		}
	}
}

func TestCapturedConfigFailuresNeverParsePrefix(t *testing.T) {
	for _, kind := range []SourceKind{SourceConfig, SourceFallbacks, SourceStandardRoutes} {
		for _, failure := range []error{textfile.ErrRead, textfile.ErrClose, textfile.ErrStat, textfile.ErrNotRegular, textfile.ErrUnsupported, textfile.ErrTooLarge, textfile.ErrNotExist} {
			t.Run(string(kind)+"/"+failure.Error(), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "loop.yaml")
				body := valid
				if kind == SourceFallbacks {
					body += "  fallbacks: fallback.yaml\n"
				}
				if kind == SourceStandardRoutes {
					body += "  routes: standard\n"
				}
				calls := 0
				got, err := loadCaptured(path, CaptureOptions{StandardRoutesPath: filepath.Join(filepath.Dir(path), "routes.yaml")}, func(k SourceKind, _ string, _ int64) ([]byte, error) {
					calls++
					if k == kind {
						return []byte(validFallbacks), failure
					}
					return []byte(body), nil
				})
				last := got.Sources[len(got.Sources)-1]
				if got.Complete || last.SHA256 != "" || last.Bytes != 0 || last.Problem == "" {
					t.Fatal("failed prefix became evidence")
				}
				if kind == SourceStandardRoutes {
					if err != nil || got.Config == nil || !got.Config.RouteList.Unreadable {
						t.Fatal("standard failure became config invalid", err)
					}
				} else if !errors.Is(err, ErrCaptureUnavailable) || got.Config != nil {
					t.Fatal("required failure admitted", err)
				}
				want := 2
				if kind == SourceConfig {
					want = 1
				}
				if calls != want {
					t.Fatalf("acquisitions %d", calls)
				}
			})
		}
	}
}

func TestCapturedConfigStandardCompatibility(t *testing.T) {
	for _, tc := range []struct{ name, body string }{{"valid", standardList}, {"invalid", "version: [fictional-secret"}, {"version", "version: 2\n"}, {"timeout", strings.Replace(standardList, "redundancy:", "probe: {timeout: 10m, every: 1h, ttl: 2h}\nredundancy:", 1)}} {
		t.Run(tc.name, func(t *testing.T) {
			path := loopFile(t, bbLoop+"  tick_timeout: 3m\n")
			routes := writeRoutes(t, tc.body)
			ordinary, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			got, err := LoadCaptured(path, CaptureOptions{StandardRoutesPath: routes})
			if err != nil || got.Config == nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Config.RouteList, ordinary.RouteList) || !reflect.DeepEqual(got.Config.FallbackSet, ordinary.FallbackSet) {
				t.Fatal("standard behavior changed")
			}
			if got.Complete == ordinary.RouteList.Unreadable {
				t.Fatal("completeness conflated with normal config validity")
			}
		})
	}
	// Never consult an ambient standard source when selection was omitted.
	path := loopFile(t, bbLoop)
	writeRoutes(t, standardList)
	got, err := LoadCaptured(path, CaptureOptions{})
	if err != nil || got.Config == nil || got.Complete || got.Sources[1].Problem != "selection_unavailable" {
		t.Fatal("invented ambient coverage", err)
	}
	routes := writeRoutes(t, standardList)
	if runtime.GOOS != "windows" {
		if err := os.Chmod(routes, 0644); err != nil {
			t.Fatal(err)
		}
		got, err := LoadCaptured(path, CaptureOptions{StandardRoutesPath: routes})
		if err != nil || got.Complete || got.Sources[1].Problem != RoutesNotPrivate {
			t.Fatal("private route admission weakened", err)
		}
	}
}

func TestCapturedConfigAliasSemantics(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "one")
	b := filepath.Join(root, "two")
	for _, d := range []string{a, b} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(a, "loop.yaml")
	alias := filepath.Join(b, "loop.yaml")
	body := strings.Replace(valid, "  prompt: Continue the loop.", "  prompt_file: prompt.md", 1)
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, alias); err != nil {
		t.Skipf("hardlink unavailable: %v", err)
	}
	first, err := LoadCaptured(path, CaptureOptions{})
	if err != nil {
		t.Fatal(err)
	}
	second, err := LoadCaptured(alias, CaptureOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if first.Sources[0].SHA256 != second.Sources[0].SHA256 || first.Config.Loop.StateDir == second.Config.Loop.StateDir || first.Config.Loop.PromptFile == second.Config.Loop.PromptFile {
		t.Fatal("alias spelling lost")
	}
	for _, p := range []string{path, alias} {
		ordinary, err := Load(p)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := LoadCaptured(p, CaptureOptions{})
		if ordinary.Loop.PromptFile != got.Config.Loop.PromptFile {
			t.Fatal("normal alias mismatch")
		}
	}
	link := filepath.Join(b, "linked.yaml")
	if err := os.Symlink(path, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	linked, err := LoadCaptured(link, CaptureOptions{})
	if err != nil || linked.Config.Loop.PromptFile != filepath.Join(b, "prompt.md") {
		t.Fatal("symlink resolved relative to target instead of spelling", err)
	}
}

func TestCapturedConfigAllResolutionFromCapture(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "loop.yaml")
	fallback := filepath.Join(dir, "routes", "fallbacks.yaml")
	body := valid + "  fallbacks: routes/fallbacks.yaml\n"
	fb := strings.Replace(validFallbacks, "/fictional/example-app", "../work", 1)
	calls := map[SourceKind]int{}
	got, err := loadCaptured(path, CaptureOptions{}, func(k SourceKind, p string, _ int64) ([]byte, error) {
		calls[k]++
		if k == SourceConfig {
			return []byte(body), nil
		}
		if p != fallback {
			t.Fatal("wrong fallback base")
		}
		return []byte(fb), nil
	})
	if err != nil || !got.Complete || calls[SourceConfig] != 1 || calls[SourceFallbacks] != 1 {
		t.Fatal("capture failed", err)
	}
	if got.Config.FallbackSet.Candidates[2].Claude.Workdir != filepath.Join(dir, "work") {
		t.Fatal("fallback did not resolve from its own spelling")
	}
	if got.Config.CheckSourceBytes([]byte(body), []byte(fb)) != nil {
		t.Fatal("parsed-byte snapshots differ")
	}
	if got.Config.CheckSourceBytes([]byte(body), []byte(fb+"#changed")) == nil {
		t.Fatal("changed fallback accepted")
	}
	// A fresh bounded capture observes a replacement; no implicit later reread
	// changes the previously returned config or digest.
	changed := strings.Replace(body, "example-loop", "changed-loop", 1)
	after, err := loadCaptured(path, CaptureOptions{}, func(k SourceKind, _ string, _ int64) ([]byte, error) {
		if k == SourceConfig {
			return []byte(changed), nil
		}
		return []byte(fb), nil
	})
	if err != nil || after.Config.Loop.Name == got.Config.Loop.Name || after.Sources[0].SHA256 == got.Sources[0].SHA256 {
		t.Fatal("replacement not distinguished")
	}
}

func TestCapturedConfigInvalidRequiredSources(t *testing.T) {
	for _, kind := range []SourceKind{SourceConfig, SourceFallbacks} {
		for _, bad := range []string{"version: [fictional-secret", strings.Replace(valid, "name: example-loop", "name: fictional-secret\n  unknown: value", 1)} {
			got, err := loadCaptured(filepath.Join(t.TempDir(), "loop.yaml"), CaptureOptions{}, func(k SourceKind, _ string, _ int64) ([]byte, error) {
				if k == kind {
					return []byte(bad), nil
				}
				return []byte(valid + "  fallbacks: fallback.yaml\n"), nil
			})
			if !errors.Is(err, ErrCapturedInvalid) || got.Config != nil || got.Complete || strings.Contains(err.Error(), "fictional-secret") {
				t.Fatal("invalid source admitted or leaked", err)
			}
		}
	}
}

// capturedStandardList keeps the shared route fixture intact except for its
// account path, which must be absolute on the host running the capture tests.
func capturedStandardList(t *testing.T) string {
	t.Helper()
	accountDir := filepath.Join(t.TempDir(), "fictional account # é")
	if !filepath.IsAbs(accountDir) {
		t.Fatal("fixture account path is not native absolute")
	}
	// A JSON string is a YAML double-quoted scalar, including Windows backslashes.
	quoted, err := json.Marshal(accountDir)
	if err != nil {
		t.Fatal(err)
	}
	const old = "account_dir: /fictional/accounts/second"
	if strings.Count(standardList, old) != 1 {
		t.Fatal("shared route fixture account field changed")
	}
	raw := strings.Replace(standardList, old, "account_dir: "+string(quoted), 1)
	routes, err := ParseRoutes([]byte(raw))
	if err != nil {
		t.Fatalf("native standard route fixture is invalid: %v", err)
	}
	if routes.Routes[2].AccountDir != accountDir {
		t.Fatal("fixture account path did not round-trip through YAML")
	}
	return raw
}

func TestCapturedConfigStandardFixturePreservesRoutes(t *testing.T) {
	raw := capturedStandardList(t)
	routes, err := ParseRoutes([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	accountDir := routes.Routes[2].AccountDir
	if !filepath.IsAbs(accountDir) || filepath.Base(accountDir) != "fictional account # é" {
		t.Fatal("fixture lost native temporary account path")
	}
	quoted, err := json.Marshal(accountDir)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Replace(raw, "account_dir: "+string(quoted), "account_dir: /fictional/accounts/second", 1) != standardList {
		t.Fatal("fixture changed route contents beyond the account path")
	}
}

func TestCapturedConfigAcquisitionContract(t *testing.T) {
	routeBytes := capturedStandardList(t)
	path := filepath.Join(t.TempDir(), "not-on-disk.yaml")
	got, err := loadCaptured(path, CaptureOptions{MaxBytes: 1}, func(SourceKind, string, int64) ([]byte, error) { return []byte(valid), nil })
	if !errors.Is(err, ErrCaptureUnavailable) || got.Config != nil || got.Sources[0].Problem != "too_large" {
		t.Fatal("oversized acquisition accepted")
	}
	calls := 0
	got, err = loadCaptured(path, CaptureOptions{StandardRoutesPath: filepath.Join(filepath.Dir(path), "also-not-on-disk.yaml")}, func(k SourceKind, _ string, _ int64) ([]byte, error) {
		calls++
		if k == SourceConfig {
			return []byte("version: 1\nloop:\n  name: example-loop\n  state_dir: state\n  prompt: Continue.\n" + bbLoop), nil
		}
		return []byte(routeBytes), nil
	})
	if err != nil || !got.Complete || got.Config.RouteList.Unreadable || calls != 2 {
		t.Fatal("standard bytes reread or not accepted", err, calls)
	}
	if got.Sources[1].SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(routeBytes))) {
		t.Fatal("standard digest not bound")
	}
}

func TestCapturedConfigRouteSymlink(t *testing.T) {
	routeBytes := capturedStandardList(t)
	path := loopFile(t, bbLoop)
	routes := writeRoutes(t, routeBytes)
	link := filepath.Join(filepath.Dir(routes), "linked.yaml")
	if err := os.Symlink(routes, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	got, err := LoadCaptured(path, CaptureOptions{StandardRoutesPath: link})
	if err != nil || !got.Complete {
		t.Fatal("owned regular-target route symlink rejected", err)
	}
	if got.Sources[1].Path != link {
		t.Fatal("source spelling discarded")
	}
}

func TestCapturedConfigDuplicate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "loop.yaml")
	bad := []byte(valid + "  name: duplicate-example\n")
	got, err := loadCaptured(path, CaptureOptions{}, func(SourceKind, string, int64) ([]byte, error) { return bad, nil })
	_, normalErr := Parse(bad)
	if normalErr == nil || !errors.Is(err, ErrCapturedInvalid) || got.Config != nil {
		t.Fatal("duplicate YAML diverged from normal parser", err)
	}
}
