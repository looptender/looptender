package capability

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter/runner"
)

func TestEveryRegisteredAdapterHasATestedVersionsEntryAndNoOrphans(t *testing.T) {
	registered := map[string]bool{}
	for _, a := range Adapters {
		if a.Registered {
			registered[a.ID] = true
		}
	}
	seen := map[string]bool{}
	for _, entry := range AdapterTestedVersions {
		if entry.Adapter == "" {
			t.Fatal("tested versions entry has empty adapter id")
		}
		if seen[entry.Adapter] {
			t.Fatalf("duplicate tested versions entry for %q", entry.Adapter)
		}
		seen[entry.Adapter] = true
		if !registered[entry.Adapter] {
			t.Errorf("orphan tested versions entry for unregistered adapter %q", entry.Adapter)
		}
		if strings.TrimSpace(entry.Note) == "" {
			t.Errorf("%s: tested versions entry requires a non-empty note", entry.Adapter)
		}
		if entry.Unpinned {
			if len(entry.Exact) != 0 || entry.MinVersion != "" {
				t.Errorf("%s: unpinned entry must not declare exact or minimum versions", entry.Adapter)
			}
		} else if len(entry.Exact) == 0 && entry.MinVersion == "" {
			t.Errorf("%s: pinned entry must declare exact versions or a minimum version", entry.Adapter)
		}
	}
	for id := range registered {
		if !seen[id] {
			t.Errorf("registered adapter %q is missing from AdapterTestedVersions", id)
		}
	}
}

func TestTestedVersionsStayInSyncWithAdapterConstants(t *testing.T) {
	claude, ok := TestedVersionsFor("claude")
	if !ok {
		t.Fatal("missing claude entry")
	}
	spec, ok := runner.SpecFor("claude")
	if !ok {
		t.Fatal("missing claude runner spec")
	}
	if !reflect.DeepEqual(claude.Exact, spec.SessionTotalVersions) {
		t.Fatalf("claude exact versions %v != runner spec %v", claude.Exact, spec.SessionTotalVersions)
	}

	cursor, ok := TestedVersionsFor("cursor")
	if !ok {
		t.Fatal("missing cursor entry")
	}
	wantCursor := make([]string, 0, len(runner.CursorInspectedVersions))
	for v, ok := range runner.CursorInspectedVersions {
		if ok {
			wantCursor = append(wantCursor, v)
		}
	}
	sort.Strings(wantCursor)
	if !reflect.DeepEqual(cursor.Exact, wantCursor) {
		t.Fatalf("cursor exact versions %v != CursorInspectedVersions %v", cursor.Exact, wantCursor)
	}
}

func TestEvaluateTestedVersion(t *testing.T) {
	cases := []struct {
		name       string
		adapterID  string
		version    string
		wantStatus TestedVersionStatus
		wantSubstr string
	}{
		{"claude tested", "claude", "2.1.341", TestedVersionTested, "2.1.341"},
		{"claude 2.1.354", "claude", "2.1.354", TestedVersionTested, "2.1.354"},
		{"claude 2.1.355", "claude", "2.1.355", TestedVersionTested, "2.1.355"},
		{"claude 2.1.357", "claude", "2.1.357", TestedVersionTested, "2.1.357"},
		{"claude 2.1.358", "claude", "2.1.358", TestedVersionTested, "2.1.358"},
		{"claude 2.1.356 not checked", "claude", "2.1.356", TestedVersionOutside, "outside"},
		{"claude between recorded versions", "claude", "2.1.353", TestedVersionOutside, "outside"},
		{"claude outside", "claude", "2.2.0", TestedVersionOutside, "outside"},
		{"claude empty", "claude", "", TestedVersionUnknown, "empty"},
		{"cursor tested", "cursor", "2026.09.18-9a7762b", TestedVersionTested, "2026.09.18-9a7762b"},
		{"cursor outside", "cursor", "2030.01.02-abcdef0", TestedVersionOutside, "outside"},
		{"bb min exact", "bb", "0.48.0", TestedVersionTested, "0.48.0"},
		{"bb inspected", "bb", "0.48.1", TestedVersionTested, "0.48.0"},
		{"bb newer", "bb", "1.2.3", TestedVersionTested, "0.48.0"},
		{"bb below min", "bb", "0.47.9", TestedVersionOutside, "below"},
		{"bb invalid semver", "bb", "unknown-build", TestedVersionUnknown, "could not be compared"},
		{"sessionpipe min exact", "sessionpipe", "0.18.0", TestedVersionTested, "0.18.0"},
		{"sessionpipe newer", "sessionpipe", "0.19.1", TestedVersionTested, "0.18.0"},
		{"sessionpipe below min", "sessionpipe", "0.17.9", TestedVersionOutside, "below"},
		{"codex unpinned", "codex", "0.1.0", TestedVersionUnpinned, "no tested version range"},
		{"acp unpinned", "acp", "", TestedVersionUnpinned, "no tested version range"},
		{"antigravity unpinned", "antigravity", "1.0.0", TestedVersionUnpinned, "no tested version range"},
		{"process unpinned", "process", "", TestedVersionUnpinned, "no tested version range"},
		{"custom unpinned", "custom", "", TestedVersionUnpinned, "no tested version range"},
		{"unknown adapter", "nonexistent", "1.0.0", TestedVersionUnknown, "no tested-versions record"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := EvaluateTestedVersion(tc.adapterID, tc.version)
			if got.Status != tc.wantStatus || !strings.Contains(got.Summary, tc.wantSubstr) {
				t.Fatalf("EvaluateTestedVersion(%q, %q) = %+v, want status %q containing %q", tc.adapterID, tc.version, got, tc.wantStatus, tc.wantSubstr)
			}
		})
	}
	acpVerdict := EvaluateTestedVersionRecord(CursorACPTestedVersions(), "1.0.106")
	if acpVerdict.Status != TestedVersionUnpinned || !acpVerdict.Unpinned {
		t.Fatalf("cursor ACP verdict = %+v, want unpinned", acpVerdict)
	}
}

func TestSessionpipeProgramPinIsTheNewestInspectedVersion(t *testing.T) {
	rec, ok := TestedVersionsFor("sessionpipe")
	if !ok || len(rec.Inspected) == 0 {
		t.Fatal("the sessionpipe entry names no inspected version")
	}
	newest := rec.Inspected[len(rec.Inspected)-1]
	raw, err := os.ReadFile(filepath.Join("..", "..", "testsessionpipe", "program", "package-lock.json"))
	if err != nil {
		t.Fatal(err)
	}
	var lock struct {
		Packages map[string]struct {
			Version      string            `json:"version"`
			Integrity    string            `json:"integrity"`
			Dependencies map[string]string `json:"dependencies"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(raw, &lock); err != nil {
		t.Fatal(err)
	}
	if len(lock.Packages) != 2 {
		t.Errorf("the lockfile names %d packages, want the check's own and sessionpipe alone", len(lock.Packages))
	}
	if asked := lock.Packages[""].Dependencies["sessionpipe"]; asked != newest {
		t.Errorf("the real-program check asks for sessionpipe %q; the newest inspected version on record is %s", asked, newest)
	}
	pinned := lock.Packages["node_modules/sessionpipe"]
	if pinned.Version != newest || !strings.HasPrefix(pinned.Integrity, "sha512-") {
		t.Errorf("the lockfile pins sessionpipe %q with integrity %q; want %s with a sha512 integrity", pinned.Version, pinned.Integrity, newest)
	}
	for _, v := range rec.Inspected {
		if got := EvaluateTestedVersionRecord(rec, v); got.Status != TestedVersionTested {
			t.Errorf("inspected version %s evaluates as %s", v, got.Status)
		}
	}
}
