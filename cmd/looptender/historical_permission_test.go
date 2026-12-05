//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

// historicalPermissionFixture is a selected Antigravity primary whose current
// turn has a valid reservation and a matching needs-user checkpoint.
func historicalPermissionFixture(t *testing.T) (cfg *config.Config, path, target, turnDir string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	path, target = portableRunnerFixture(t)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	turnDir = filepath.Join(target, "acp-turns", strings.Repeat("a", 64))
	write(t, filepath.Join(turnDir, "acp-needs-user.json"), historicalPermissionRecord(""), 0600)
	if got := historicalPermission(cfg, ""); got != "permission_observed" {
		t.Fatalf("fixture control: permissionHistory = %q", got)
	}
	return cfg, path, target, turnDir
}

// historicalPermissionRecord is the fixture turn's identity record. extra is
// spliced in before the closing brace.
func historicalPermissionRecord(extra string) string {
	return `{"version":1,"turn":"` + strings.Repeat("a", 64) + `","sessionId":"example-session"` + extra + `}`
}

// Malformed identity records are unreadable evidence, never a positive fact.
// Each malformed record would parse to the same identity if its guard were
// removed: the duplicate repeats an existing key with the same value, the
// unknown key keeps the three required ones, and the oversized record is valid
// JSON padded with whitespace.
func TestHistoricalPermissionMalformedRecordsUnavailable(t *testing.T) {
	malformed := map[string]string{
		"duplicate_key": historicalPermissionRecord(`,"sessionId":"example-session"`),
		"unknown_key":   historicalPermissionRecord(`,"permission":"example"`),
		"oversized":     historicalPermissionRecord(strings.Repeat(" ", 4096)),
	}
	for _, name := range []string{"acp-prompt-reserved.json", "acp-needs-user.json", "acp-hold-adopted.json"} {
		for kind, body := range malformed {
			t.Run(strings.TrimSuffix(name, ".json")+"/"+kind, func(t *testing.T) {
				cfg, _, _, td := historicalPermissionFixture(t)
				write(t, filepath.Join(td, name), body, 0600)
				if got := historicalPermission(cfg, ""); got != "unavailable" {
					t.Fatalf("permissionHistory = %q, want unavailable", got)
				}
			})
		}
	}
}

// An aggregate outcome that disagrees with the checkpoint makes the turn's
// evidence unavailable. Consistent outcomes keep the historical fact, whatever
// they say about how the turn ended.
func TestHistoricalPermissionConflictingOutcome(t *testing.T) {
	outcome := func(turn, session string, returned, needsUser, failed bool) string {
		b, err := json.Marshal(map[string]any{"version": 1, "turn": turn, "sessionId": session, "returned": returned, "needsUser": needsUser, "failed": failed})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	turn, other := strings.Repeat("a", 64), strings.Repeat("d", 64)
	for _, c := range []struct {
		name      string
		needsUser bool // keep the needs-user checkpoint
		outcome   string
		want      string
	}{
		{"consistent_needs_user", true, outcome(turn, "example-session", false, true, false), "permission_observed"},
		{"consistent_failed", true, outcome(turn, "example-session", false, false, true), "permission_observed"},
		{"returned_beside_needs_user", true, outcome(turn, "example-session", true, false, false), "unavailable"},
		{"different_session", true, outcome(turn, "other-session", false, true, false), "unavailable"},
		{"different_turn", true, outcome(other, "example-session", false, true, false), "unavailable"},
		{"needs_user_without_checkpoint", false, outcome(turn, "example-session", false, true, false), "unavailable"},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg, _, _, td := historicalPermissionFixture(t)
			if !c.needsUser {
				if err := os.Remove(filepath.Join(td, "acp-needs-user.json")); err != nil {
					t.Fatal(err)
				}
			}
			write(t, filepath.Join(td, "acp-outcome.json"), c.outcome, 0600)
			if got := historicalPermission(cfg, ""); got != c.want {
				t.Fatalf("permissionHistory = %q, want %q", got, c.want)
			}
		})
	}
}

// A consumer built before permissionHistory existed decodes the same status
// JSON without error, and every field it knows is byte-for-byte what status
// reports when there is no history to show.
func TestHistoricalPermissionOlderStatusConsumer(t *testing.T) {
	type olderSession struct {
		State        string `json:"state"`
		ID           string `json:"id,omitempty"`
		Source       string `json:"source"`
		LiveVerified bool   `json:"liveVerified"`
		Message      string `json:"message"`
	}
	type olderStatus struct {
		TargetSession *olderSession `json:"targetSession"`
	}
	_, path, _, td := historicalPermissionFixture(t)
	statusJSON := func() []byte {
		t.Helper()
		var out, stderr bytes.Buffer
		if code := run(context.Background(), []string{"status", "-c", path, "--json"}, &out, &stderr); code != 0 {
			t.Fatal(code, stderr.String())
		}
		return out.Bytes()
	}
	// The older consumer's own reading of a target session, re-encoded.
	older := func(raw []byte) (olderSession, []byte) {
		t.Helper()
		var o olderStatus
		if err := json.Unmarshal(raw, &o); err != nil || o.TargetSession == nil {
			t.Fatal("older consumer rejected status JSON", err)
		}
		b, err := json.Marshal(o.TargetSession)
		if err != nil {
			t.Fatal(err)
		}
		return *o.TargetSession, b
	}
	withField := statusJSON()
	var raw struct {
		TargetSession map[string]json.RawMessage `json:"targetSession"`
	}
	if err := json.Unmarshal(withField, &raw); err != nil || string(raw.TargetSession["permissionHistory"]) != `"permission_observed"` {
		t.Fatalf("fixture did not report the new field: %s", raw.TargetSession["permissionHistory"])
	}
	gotSession, got := older(withField)
	if err := os.Remove(filepath.Join(td, "acp-needs-user.json")); err != nil {
		t.Fatal(err)
	}
	withoutField := statusJSON()
	if bytes.Contains(withoutField, []byte("permissionHistory")) {
		t.Fatal("absent history was reported")
	}
	_, want := older(withoutField)
	if !bytes.Equal(got, want) || gotSession.State != "saved" || gotSession.ID != "example-session" {
		t.Fatalf("existing session fields changed:\n got %s\nwant %s", got, want)
	}
	// Every key other than the new one is identical in the raw object too.
	delete(raw.TargetSession, "permissionHistory")
	var before struct {
		TargetSession map[string]json.RawMessage `json:"targetSession"`
	}
	if err := json.Unmarshal(withoutField, &before); err != nil || len(before.TargetSession) != len(raw.TargetSession) {
		t.Fatal("targetSession keys changed beside the new field")
	}
	for k, v := range before.TargetSession {
		if !bytes.Equal(raw.TargetSession[k], v) {
			t.Fatalf("targetSession.%s changed: %s != %s", k, raw.TargetSession[k], v)
		}
	}
}

// permissionTree is every file's path and bytes under dir, for asserting that
// status wrote nothing.
func permissionTree(t *testing.T, dir string) string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		files = append(files, p+"="+string(b))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(files, "|")
}

func copyPermissionTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		if e.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0700)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), b, 0600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A source that changes between the capture before the runner read and the
// one after it makes the whole status answer unavailable, even when each
// capture alone is valid and the replacement holds identical bytes. Without
// a change, a full status run leaves the runtime tree byte-identical.
func TestHistoricalPermissionSourceChangedBetweenReads(t *testing.T) {
	for _, change := range []string{"none", "config_bytes", "config_retargeted", "target_replaced", "selected_fallback"} {
		t.Run(change, func(t *testing.T) {
			_, link, target, _ := historicalPermissionFixture(t)
			// Load through a symlink so a retarget to an identical copy keeps
			// the config's content and digest but changes the resolved source.
			root := filepath.Dir(link)
			first, second := filepath.Join(root, "loop-a.yaml"), filepath.Join(root, "loop-b.yaml")
			if err := os.Rename(link, first); err != nil {
				t.Fatal(err)
			}
			copyPermissionTree(t, first, second)
			if err := os.Symlink(first, link); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(link)
			if err != nil {
				t.Fatal(err)
			}
			original := inspectPermission
			t.Cleanup(func() { inspectPermission = original })
			inspectPermission = func(dir, session string) (bool, error) {
				observed, err := original(dir, session)
				switch change {
				case "config_bytes":
					f, ferr := os.OpenFile(first, os.O_APPEND|os.O_WRONLY, 0)
					if ferr != nil {
						t.Fatal(ferr)
					}
					if _, ferr = f.WriteString("# changed\n"); ferr != nil {
						t.Fatal(ferr)
					}
					f.Close()
				case "config_retargeted":
					if err := os.Remove(link); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(second, link); err != nil {
						t.Fatal(err)
					}
				case "target_replaced":
					if err := os.Rename(target, target+".old"); err != nil {
						t.Fatal(err)
					}
					copyPermissionTree(t, target+".old", target)
				case "selected_fallback":
					write(t, filepath.Join(cfg.Loop.StateDir, "state.json"), `{"activeTarget":"fallback"}`, 0600)
				}
				return observed, err
			}
			want := "unavailable"
			if change == "none" {
				want = "permission_observed"
				before := permissionTree(t, cfg.Loop.StateDir)
				var out, stderr bytes.Buffer
				if code := run(context.Background(), []string{"status", "-c", link, "--json"}, &out, &stderr); code != 0 {
					t.Fatal(code, stderr.String())
				}
				var j statusOut
				if json.Unmarshal(out.Bytes(), &j) != nil || j.TargetSession == nil || j.TargetSession.PermissionHistory != want {
					t.Fatalf("full status path: %s", out.String())
				}
				if permissionTree(t, cfg.Loop.StateDir) != before {
					t.Fatal("status changed the runtime tree")
				}
			}
			if got := historicalPermission(cfg, ""); got != want {
				t.Fatalf("permissionHistory = %q, want %q", got, want)
			}
		})
	}
}
