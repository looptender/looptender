package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func checkedVersion(version, digit string, passed bool, at time.Time) ClaudeVersion {
	v := ClaudeVersion{Version: version, SHA256: strings.Repeat(digit, 64), At: at, Looptender: "example", Revision: ClaudeCheckRevision, Passed: passed}
	if !passed {
		v.FailedCase = "cap"
	}
	return v
}

func TestAFailureReplacesAPassAndRemoveKeepsFailures(t *testing.T) {
	path := filepath.Join(t.TempDir(), "example", ClaudeVersionsFileName)
	at := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	record := func(v ClaudeVersion) {
		t.Helper()
		if err := RecordClaudeVersion(path, v); err != nil {
			t.Fatal(err)
		}
	}
	record(checkedVersion("2.1.350", "a", true, at))
	record(checkedVersion("2.1.350", "b", true, at))
	record(checkedVersion("2.1.350", "a", false, at.Add(time.Hour)))
	if err := RecordClaudeVersion(path, checkedVersion("2.1.350", "a", true, at)); !errors.Is(err, ErrLaterCheckFailed) {
		t.Errorf("an earlier pass replaced a later failure: %v", err)
	}
	v, err := LoadClaudeVersions(path)
	if err != nil || len(v.Programs) != 2 {
		t.Fatalf("%+v %v", v, err)
	}
	if p, ok := v.Find(strings.Repeat("a", 64)); !ok || p.Passed || p.Counts() {
		t.Errorf("%+v", p)
	}
	if removed, failures, err := RemoveClaudeVersion(path, "2.1.350"); removed != 1 || failures != 1 || err != nil {
		t.Errorf("%d %d %v", removed, failures, err)
	}
	record(checkedVersion("2.1.350", "a", true, at.Add(2*time.Hour)))
	if v, err = LoadClaudeVersions(path); err != nil || len(v.Programs) != 1 || !v.Programs[0].Counts() {
		t.Errorf("%+v %v", v, err)
	}
}

func TestAVersionRecordThatIsNotWholeIsUnreadable(t *testing.T) {
	path := filepath.Join(t.TempDir(), ClaudeVersionsFileName)
	if v, err := LoadClaudeVersions(path); err != nil || len(v.Programs) != 0 {
		t.Fatalf("no file: %+v %v", v, err)
	}
	entry := func(fields string) string {
		return `{"claudeVersion":"2.1.350","sha256":"` + strings.Repeat("a", 64) + `","checkedAt":"2026-12-20T09:00:00Z","checkRevision":1` + fields + `}`
	}
	good := entry(`,"passed":true`)
	for body, readable := range map[string]bool{
		`{"version":1,"programs":[` + good + `]}`: true,
		``:                                 false,
		`{}`:                               false,
		`{"version":2,"programs":[]}`:      false,
		`{"version":1,"programs":[` + good: false,
		`{"version":1,"programs":[` + good + `,` + good + `]}`:                          false,
		`{"version":1,"programs":[` + entry("") + `]}`:                                  false,
		`{"version":1,"programs":[` + entry(`,"passed":true,"failedCase":"cap"`) + `]}`: false,
		`{"version":1,"programs":[{"claudeVersion":"2.1.350","passed":true}]}`:          false,
		strings.Repeat(" ", claudeVersionsLimit) + `{"version":1,"programs":[]}`:        false,
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadClaudeVersions(path)
		if (err == nil) != readable {
			t.Errorf("%.120s: %v", body, err)
		}
		if err != nil && RecordClaudeVersion(path, checkedVersion("2.1.350", "b", true, time.Now())) == nil {
			t.Errorf("%.120s: a record was written over", body)
		}
	}
	os.Remove(path)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadClaudeVersions(path); err == nil {
		t.Error("a folder was read as a record")
	}
}
