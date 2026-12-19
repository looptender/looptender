package conformance

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

type fixtureProvenanceManifest struct {
	Version  int                      `json:"version"`
	Fixtures []fixtureProvenanceEntry `json:"fixtures"`
}

type fixtureProvenanceEntry struct {
	Path              string `json:"path"`
	Upstream          string `json:"upstream"`
	UpstreamVersion   string `json:"upstreamVersion"`
	CapturedDate      string `json:"capturedDate"`
	CaptureMethod     string `json:"captureMethod"`
	RerecordProcedure string `json:"rerecordProcedure"`
}

var allowedCaptureMethods = map[string]bool{
	"recorded_live_redacted": true,
	"spec_vector":            true,
	"synthetic_from_docs":    true,
	"synthetic_internal":     true,
}

var trackedFixtureExtensions = map[string]bool{
	".json":   true,
	".jsonl":  true,
	".md":     true,
	".golden": true,
	".yaml":   true,
	".yml":    true,
}

var excludedFixtureBaseNames = map[string]bool{
	"README.md":     true,
	"INTEGRATED.md": true,
}

var forbiddenProvenancePatterns = []*regexp.Regexp{
	regexp.MustCompile(`/Users/[A-Za-z0-9._-]+/`),
	regexp.MustCompile(`/home/[A-Za-z0-9._-]+/`),
	regexp.MustCompile(`[A-Za-z]:\\Users\\`),
	regexp.MustCompile(`ghp_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`sk-ant-[A-Za-z0-9_-]{10,}`),
	regexp.MustCompile(`sk-proj-[A-Za-z0-9_-]{10,}`),
	regexp.MustCompile(`AIza[0-9A-Za-z_-]{20,}`),
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	regexp.MustCompile(`BEGIN [A-Z ]*PRIVATE KEY`),
	regexp.MustCompile(`xox[bp]-[A-Za-z0-9-]{10,}`),
}

func TestFixtureProvenance(t *testing.T) {
	root := repoRoot(t)
	manifestRel := "testdata/fixture-provenance.json"
	manifestPath := filepath.Join(root, filepath.FromSlash(manifestRel))

	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read %s: %v", manifestRel, err)
	}

	for _, re := range forbiddenProvenancePatterns {
		if match := re.Find(raw); match != nil {
			t.Errorf("%s contains forbidden pattern %q", manifestRel, string(match))
		}
	}

	var manifest fixtureProvenanceManifest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&manifest); err != nil {
		t.Fatalf("decode %s: %v", manifestRel, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		t.Fatalf("%s has unexpected trailing JSON data", manifestRel)
	}

	if manifest.Version != 1 {
		t.Fatalf("%s version = %d, want 1", manifestRel, manifest.Version)
	}
	if len(manifest.Fixtures) == 0 {
		t.Fatalf("%s has no fixture entries", manifestRel)
	}

	docRel := "docs/fixture-provenance.md"
	anchors := markdownHeadingAnchors(t, filepath.Join(root, filepath.FromSlash(docRel)))

	manifestPaths := make(map[string]bool, len(manifest.Fixtures))
	prevPath := ""
	for i, entry := range manifest.Fixtures {
		if entry.Path == "" {
			t.Errorf("fixtures[%d]: empty path", i)
			continue
		}
		if strings.Contains(entry.Path, "\\") || strings.HasPrefix(entry.Path, "./") || strings.HasPrefix(entry.Path, "/") || path.Clean(entry.Path) != entry.Path {
			t.Errorf("fixtures[%d]: path %q must be a clean repo-relative POSIX path", i, entry.Path)
		}
		if entry.Path == manifestRel {
			t.Errorf("fixtures[%d]: manifest must not list itself (%s)", i, manifestRel)
		}
		if prevPath != "" && entry.Path <= prevPath {
			t.Errorf("fixtures[%d]: path %q is out of sorted unique order after %q", i, entry.Path, prevPath)
		}
		prevPath = entry.Path
		manifestPaths[entry.Path] = true

		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(entry.Path)))
		if err != nil {
			t.Errorf("fixtures[%d] (%s): stat failed: %v", i, entry.Path, err)
		} else if info.IsDir() {
			t.Errorf("fixtures[%d] (%s): path is a directory, want file", i, entry.Path)
		}

		if strings.TrimSpace(entry.Upstream) == "" {
			t.Errorf("fixtures[%d] (%s): upstream must be non-empty", i, entry.Path)
		}
		if strings.TrimSpace(entry.UpstreamVersion) == "" {
			t.Errorf("fixtures[%d] (%s): upstreamVersion must be non-empty", i, entry.Path)
		}
		parsedDate, err := time.Parse(time.DateOnly, entry.CapturedDate)
		if err != nil || parsedDate.Format(time.DateOnly) != entry.CapturedDate {
			t.Errorf("fixtures[%d] (%s): capturedDate %q must be a valid YYYY-MM-DD date", i, entry.Path, entry.CapturedDate)
		}
		if !allowedCaptureMethods[entry.CaptureMethod] {
			t.Errorf("fixtures[%d] (%s): captureMethod %q is not allowlisted", i, entry.Path, entry.CaptureMethod)
		}

		prefix := docRel + "#"
		if !strings.HasPrefix(entry.RerecordProcedure, prefix) {
			t.Errorf("fixtures[%d] (%s): rerecordProcedure %q must start with %q", i, entry.Path, entry.RerecordProcedure, prefix)
		} else {
			anchor := strings.TrimPrefix(entry.RerecordProcedure, prefix)
			if anchor == "" || !anchors[anchor] {
				t.Errorf("fixtures[%d] (%s): rerecordProcedure anchor %q not found in %s", i, entry.Path, anchor, docRel)
			}
		}
	}

	discovered := discoverTrackedFixtures(t, root, manifestRel)
	for _, rel := range discovered {
		if !manifestPaths[rel] {
			t.Errorf("tracked fixture %s is missing from %s", rel, manifestRel)
		}
	}
	discoveredSet := make(map[string]bool, len(discovered))
	for _, rel := range discovered {
		discoveredSet[rel] = true
	}
	for _, entry := range manifest.Fixtures {
		if !discoveredSet[entry.Path] {
			t.Errorf("manifest entry %s does not match tracked fixture inclusion rules", entry.Path)
		}
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("resolve repo root from %s: %v", file, err)
	}
	return root
}

func discoverTrackedFixtures(t *testing.T, root, manifestRel string) []string {
	t.Helper()
	var dirs []string
	for _, rel := range []string{"testdata", "cmd/looptender/testdata"} {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if info, err := os.Stat(full); err == nil && info.IsDir() {
			dirs = append(dirs, rel)
		}
	}
	internalMatches, err := filepath.Glob(filepath.Join(root, "internal", "*", "testdata"))
	if err != nil {
		t.Fatalf("glob internal/*/testdata: %v", err)
	}
	for _, full := range internalMatches {
		info, err := os.Stat(full)
		if err != nil || !info.IsDir() {
			continue
		}
		rel, err := filepath.Rel(root, full)
		if err != nil {
			t.Fatalf("rel %s: %v", full, err)
		}
		dirs = append(dirs, filepath.ToSlash(rel))
	}

	found := make(map[string]bool)
	for _, dirRel := range dirs {
		dirFull := filepath.Join(root, filepath.FromSlash(dirRel))
		err := filepath.WalkDir(dirFull, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			relPath, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			relPosix := filepath.ToSlash(relPath)
			if d.IsDir() {
				if relPosix == "internal/scenario/testdata/released" {
					return filepath.SkipDir
				}
				return nil
			}
			if relPosix == manifestRel {
				return nil
			}
			if excludedFixtureBaseNames[path.Base(relPosix)] {
				return nil
			}
			if !trackedFixtureExtensions[strings.ToLower(path.Ext(relPosix))] {
				return nil
			}
			found[relPosix] = true
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dirRel, err)
		}
	}

	pluginMatches, err := filepath.Glob(filepath.Join(root, "integrations", "bb-plugin-keepgoing", "*.fixture.json"))
	if err != nil {
		t.Fatalf("glob bb-plugin fixtures: %v", err)
	}
	for _, full := range pluginMatches {
		info, err := os.Stat(full)
		if err != nil || info.IsDir() {
			continue
		}
		rel, err := filepath.Rel(root, full)
		if err != nil {
			t.Fatalf("rel %s: %v", full, err)
		}
		found[filepath.ToSlash(rel)] = true
	}

	out := make([]string, 0, len(found))
	for rel := range found {
		out = append(out, rel)
	}
	sort.Strings(out)
	return out
}

func markdownHeadingAnchors(t *testing.T, docPath string) map[string]bool {
	t.Helper()
	data, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("read %s: %v", docPath, err)
	}
	anchors := make(map[string]bool)
	inFence := false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			continue
		}
		if inFence || !strings.HasPrefix(trimmed, "#") {
			continue
		}
		heading := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
		if heading == "" {
			continue
		}
		anchors[githubHeadingSlug(heading)] = true
	}
	return anchors
}

func githubHeadingSlug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}
