//go:build unix

package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func recordedVersions(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), config.ClaudeVersionsFileName)
	old := config.ClaudeVersionsPath
	config.ClaudeVersionsPath = func() (string, error) { return path, nil }
	t.Cleanup(func() { config.ClaudeVersionsPath = old })
	return path
}

func TestADeviceRecordDecidesHowAResumedTurnCounts(t *testing.T) {
	const listedVersion, newVersion = "2.1.346", "2.1.999"
	pass := func(version, sum string) config.ClaudeVersion {
		return config.ClaudeVersion{Version: version, SHA256: sum, At: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC), Looptender: "example", Revision: config.ClaudeCheckRevision, Passed: true}
	}
	failure := func(version, sum string) config.ClaudeVersion {
		v := pass(version, sum)
		v.Passed, v.FailedCase = false, CaseCap
		return v
	}
	earlierCheck := func(v config.ClaudeVersion) config.ClaudeVersion { v.Revision++; return v }
	other := strings.Repeat("a", 64)
	for _, tc := range []struct {
		name, version string
		record        func(sum string) config.ClaudeVersion
		raw           string
		want          float64
		counted       string
	}{
		{"no record, listed", listedVersion, nil, "", 0.21, decide.CountedDifference},
		{"no record, new", newVersion, nil, "", 0.42, decide.CountedVersionNotChecked},
		{"a pass", newVersion, func(s string) config.ClaudeVersion { return pass(newVersion, s) }, "", 0.21, decide.CountedDifferenceOnDevice},
		{"a pass of a listed version", listedVersion, func(s string) config.ClaudeVersion { return pass(listedVersion, s) }, "", 0.21, decide.CountedDifference},
		{"a pass of another program", newVersion, func(string) config.ClaudeVersion { return pass(newVersion, other) }, "", 0.42, decide.CountedVersionNotChecked},
		{"a pass recorded for another version", newVersion, func(s string) config.ClaudeVersion { return pass("2.1.998", s) }, "", 0.42, decide.CountedVersionNotChecked},
		{"a pass from another check revision", newVersion, func(s string) config.ClaudeVersion { return earlierCheck(pass(newVersion, s)) }, "", 0.42, decide.CountedVersionNotChecked},
		{"a failure of a listed version", listedVersion, func(s string) config.ClaudeVersion { return failure(listedVersion, s) }, "", 0.42, decide.CountedVersionFailed},
		{"a failure from another check revision", listedVersion, func(s string) config.ClaudeVersion { return earlierCheck(failure(listedVersion, s)) }, "", 0.42, decide.CountedVersionFailed},
		{"a failure of another program", listedVersion, func(string) config.ClaudeVersion { return failure(listedVersion, other) }, "", 0.21, decide.CountedDifference},
		{"an unreadable record", listedVersion, nil, "{", 0.42, decide.CountedVersionNotChecked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := recordedVersions(t)
			c := newStandInClaude(t)
			c.version = tc.version + " (Claude Code)"
			sum, err := fileSHA256(c.cli)
			if err != nil {
				t.Fatal(err)
			}
			if tc.record != nil {
				if err := config.RecordClaudeVersion(path, tc.record(sum)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.raw != "" {
				if err := os.WriteFile(path, []byte(tc.raw), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			wantSpend(t, "first", c.turn(t, standInResult(sessionA, 0.21, 100, listed(100, 0.21)), 0), 0.21, decide.PriceListed, decide.CountedFirstTurn)
			wantSpend(t, "resumed", c.turn(t, standInResult(sessionA, 0.42, 100, listed(200, 0.42)), 0), tc.want, decide.PriceListed, tc.counted)
		})
	}
}

func TestTheHashedProgramIsTheOneTheTurnStarts(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	for _, dir := range []string{first, second} {
		if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("example"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", first)
	for name, tc := range map[string]struct {
		set  Settings
		want string
	}{
		"from the path":            {Settings{CLI: "claude"}, filepath.Join(first, "claude")},
		"from the route's own":     {Settings{CLI: "claude", Env: map[string]string{"PATH": "/fictional:" + second}}, filepath.Join(second, "claude")},
		"an absolute path":         {Settings{CLI: "/fictional/claude"}, "/fictional/claude"},
		"beside the work folder":   {Settings{CLI: "bin/claude", Workdir: second}, filepath.Join(second, "bin/claude")},
		"a program nobody can run": {Settings{CLI: "example-missing"}, ""},
	} {
		if got := (&Headless{set: tc.set}).program(); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}
