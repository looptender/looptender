package capability

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/looptender/looptender/internal/adapter/runner"
)

type TestedVersionStatus string

const (
	TestedVersionTested   TestedVersionStatus = "tested"
	TestedVersionOutside  TestedVersionStatus = "outside"
	TestedVersionUnpinned TestedVersionStatus = "unpinned"
	TestedVersionUnknown  TestedVersionStatus = "unknown"
)

type TestedVersions struct {
	Adapter    string   `json:"adapter"`
	Exact      []string `json:"exact,omitempty"`
	MinVersion string   `json:"minVersion,omitempty"`
	Inspected  []string `json:"inspected,omitempty"`
	Unpinned   bool     `json:"unpinned,omitempty"`
	Note       string   `json:"note"`
}

type TestedVersionVerdict struct {
	Adapter    string              `json:"adapter"`
	Version    string              `json:"version,omitempty"`
	Status     TestedVersionStatus `json:"status"`
	Summary    string              `json:"summary"`
	Recorded   []string            `json:"recorded,omitempty"`
	MinVersion string              `json:"minVersion,omitempty"`
	Unpinned   bool                `json:"unpinned,omitempty"`
}

var semverPattern = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)`)

func sortedMapKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k, ok := range m {
		if ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func claudeTestedVersions() []string {
	if spec, ok := runner.SpecFor("claude"); ok && len(spec.SessionTotalVersions) > 0 {
		return append([]string(nil), spec.SessionTotalVersions...)
	}
	return []string{"2.1.337", "2.1.341", "2.1.346"}
}

var AdapterTestedVersions = []TestedVersions{
	{
		Adapter:    "bb",
		MinVersion: "0.48.0",
		Inspected:  []string{"0.48.1"},
		Note:       "Requires BB 0.48.0 or later (plugin engines.bb >=0.48); bundled provider and retry shapes were inspected on BB 0.48.1.",
	},
	{
		Adapter: "claude",
		Exact:   claudeTestedVersions(),
		Note:    "Recorded against Claude Code CLI versions 2.1.337, 2.1.341, and 2.1.346 (minimum documented usage reader 2.1.326).",
	},
	{
		Adapter:  "codex",
		Unpinned: true,
		Note:     "No fixed upstream Codex CLI version range is pinned; compatibility is exercised with stand-in fixtures and structured probes.",
	},
	{
		Adapter: "cursor",
		Exact:   sortedMapKeys(runner.CursorInspectedVersions),
		Note:    "Print-mode status and stream formats were inspected against Grok Build (formerly Cursor) 2026.09.18-9a7762b on macOS; ACP transport has no pinned CLI version range and negotiates protocol capabilities.",
	},
	{
		Adapter:  "antigravity",
		Unpinned: true,
		Note:     "No fixed upstream Antigravity CLI version range is pinned; compatibility uses ACP protocol capability negotiation and stand-in fixtures.",
	},
	{
		Adapter:  "acp",
		Unpinned: true,
		Note:     "User-supplied ACP agent command; no fixed upstream CLI version range is pinned and protocol capabilities are negotiated first.",
	},
	{
		Adapter:  "process",
		Unpinned: true,
		Note:     "User-supplied wrapper commands; no fixed upstream CLI version range is pinned.",
	},
	{
		Adapter:    "sessionpipe",
		MinVersion: "0.18.0",
		Note:       "Requires sessionpipe 0.18.0 or later for tier-0 event streams and hooks.",
	},
	{
		Adapter:  "custom",
		Unpinned: true,
		Note:     "User-supplied command definition; no fixed upstream CLI version range is pinned.",
	},
}

func CursorACPTestedVersions() TestedVersions {
	return TestedVersions{
		Adapter:  "cursor",
		Unpinned: true,
		Note:     "Grok Build ACP transport has no fixed upstream CLI version range pinned; compatibility uses ACP protocol capability negotiation and stand-in fixtures.",
	}
}

func cloneTestedVersions(in TestedVersions) TestedVersions {
	out := in
	if len(in.Exact) > 0 {
		out.Exact = append([]string(nil), in.Exact...)
	}
	if len(in.Inspected) > 0 {
		out.Inspected = append([]string(nil), in.Inspected...)
	}
	return out
}

func TestedVersionsFor(adapterID string) (TestedVersions, bool) {
	for _, entry := range AdapterTestedVersions {
		if entry.Adapter == adapterID {
			return cloneTestedVersions(entry), true
		}
	}
	return TestedVersions{}, false
}

func EvaluateTestedVersion(adapterID, version string) TestedVersionVerdict {
	rec, ok := TestedVersionsFor(adapterID)
	if !ok {
		return TestedVersionVerdict{
			Adapter: adapterID,
			Version: strings.TrimSpace(version),
			Status:  TestedVersionUnknown,
			Summary: fmt.Sprintf("adapter %q has no tested-versions record", adapterID),
		}
	}
	return EvaluateTestedVersionRecord(rec, version)
}

func EvaluateTestedVersionRecord(rec TestedVersions, version string) TestedVersionVerdict {
	v := strings.TrimSpace(version)
	verdict := TestedVersionVerdict{
		Adapter:    rec.Adapter,
		Version:    v,
		MinVersion: rec.MinVersion,
		Unpinned:   rec.Unpinned,
	}
	if len(rec.Exact) > 0 {
		verdict.Recorded = append([]string(nil), rec.Exact...)
	} else if len(rec.Inspected) > 0 {
		verdict.Recorded = append([]string(nil), rec.Inspected...)
	}
	if rec.Unpinned {
		verdict.Status = TestedVersionUnpinned
		verdict.Summary = "no tested version range is recorded; compatibility is not inferred from the version alone"
		return verdict
	}
	if v == "" {
		verdict.Status = TestedVersionUnknown
		verdict.Summary = "detected version is empty or unrecognized"
		return verdict
	}
	if len(rec.Exact) > 0 {
		for _, want := range rec.Exact {
			if v == want {
				verdict.Status = TestedVersionTested
				verdict.Summary = fmt.Sprintf("version %s is in the recorded tested versions (%s)", v, strings.Join(rec.Exact, ", "))
				return verdict
			}
		}
		verdict.Status = TestedVersionOutside
		verdict.Summary = fmt.Sprintf("version %s is outside the recorded tested versions (%s)", v, strings.Join(rec.Exact, ", "))
		return verdict
	}
	if rec.MinVersion != "" {
		gotSemver, okGot := parseSemverCore(v)
		minSemver, okMin := parseSemverCore(rec.MinVersion)
		if !okGot || !okMin {
			verdict.Status = TestedVersionUnknown
			verdict.Summary = fmt.Sprintf("version %q could not be compared against minimum tested version %s", v, rec.MinVersion)
			return verdict
		}
		if semverLess(gotSemver, minSemver) {
			verdict.Status = TestedVersionOutside
			verdict.Summary = fmt.Sprintf("version %s is below the minimum tested version %s", v, rec.MinVersion)
			return verdict
		}
		verdict.Status = TestedVersionTested
		verdict.Summary = fmt.Sprintf("version %s meets the minimum tested version %s", v, rec.MinVersion)
		return verdict
	}
	verdict.Status = TestedVersionUnknown
	verdict.Summary = "no tested version rule is configured for this adapter"
	return verdict
}

func parseSemverCore(s string) ([3]int, bool) {
	var out [3]int
	m := semverPattern.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return out, false
	}
	for i := range out {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

func semverLess(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}
