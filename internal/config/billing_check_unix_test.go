//go:build unix

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/billing"
)

func TestAccountSettingsThatAreNotARegularFileAreUnreadable(t *testing.T) {
	dir := accountDirWith(t, "")
	if err := syscall.Mkfifo(filepath.Join(dir, "settings.json"), 0o600); err != nil {
		t.Skip("no FIFO on this system")
	}
	done := make(chan error, 1)
	go func() {
		_, err := ReadAccountSettings(dir)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a FIFO was read as settings")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reading a FIFO blocked")
	}
}

func recordRouterFronts(t *testing.T, perm os.FileMode, fronts map[string]string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "router")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	entries := map[string]any{}
	for path, url := range fronts {
		entries[path] = map[string]any{"clientId": "example-client", "path": path, "record": map[string]any{"original": "", "written": "example", "baseUrl": url, "secretDigest": "example"}}
	}
	raw, err := json.Marshal(map[string]any{"entries": entries})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, routerPointerStateName), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, perm); err != nil {
		t.Fatal(err)
	}
	old := RouterStateDir
	RouterStateDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { RouterStateDir = old })
	return dir
}

func TestOnlyTheRoutersRecordedFrontReadsAsSubscription(t *testing.T) {
	const front = "http://127.0.0.1:43123"
	marked := `{"env":{"ANTHROPIC_BASE_URL":"` + front + `","_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL":"1"}}`
	unmarked := `{"env":{"ANTHROPIC_BASE_URL":"` + front + `"}}`
	derive := func(dir string) (billing.Derived, bool, error) {
		s, err := ReadAccountSettings(dir)
		if err != nil {
			return billing.Derived{}, false, err
		}
		d, err := billing.Derive(s)
		return d, s.Router == billing.RouterStateUnread, err
	}
	moveStateOut := func(t *testing.T, stateDir string, perm os.FileMode, link bool) {
		state := filepath.Join(stateDir, routerPointerStateName)
		raw, err := os.ReadFile(state)
		if err != nil {
			t.Fatal(err)
		}
		if !link {
			if err := os.Chmod(state, perm); err != nil {
				t.Fatal(err)
			}
			return
		}
		outside := filepath.Join(t.TempDir(), "elsewhere.json")
		if err := os.WriteFile(outside, raw, perm); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(state); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, state); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name     string
		settings string
		record   func(dir string) map[string]string
		perm     os.FileMode
		rawState string
		fix      func(t *testing.T, stateDir string)
		want     billing.Basis
		unread   bool
	}{
		{"recorded front", marked, func(d string) map[string]string { return map[string]string{filepath.Join(d, "settings.json"): front} }, 0o700, "", nil, billing.Subscription, false},
		{"recorded front with a trailing slash", unmarked, func(d string) map[string]string {
			return map[string]string{filepath.Join(d, "settings.json"): front + "/"}
		}, 0o700, "", nil, billing.Subscription, false},
		{"another directory's front", marked, func(string) map[string]string {
			return map[string]string{filepath.Join(t.TempDir(), "settings.json"): front}
		}, 0o700, "", nil, billing.Local, false},
		{"a different front address", marked, func(d string) map[string]string {
			return map[string]string{filepath.Join(d, "settings.json"): "http://127.0.0.1:9"}
		}, 0o700, "", nil, billing.Local, false},
		{"no router state, marker only", marked, nil, 0, "", nil, billing.Local, false},
		{"router state not private, marker", marked, func(d string) map[string]string { return map[string]string{filepath.Join(d, "settings.json"): front} }, 0o755, "", nil, billing.Local, true},
		{"router state not private, no marker", unmarked, func(d string) map[string]string { return map[string]string{filepath.Join(d, "settings.json"): front} }, 0o755, "", nil, billing.Local, true},
		{"router state invalid, marker", marked, func(string) map[string]string { return map[string]string{} }, 0o700, "{", nil, billing.Local, true},
		{"state file is a symlink to a private file elsewhere", marked, func(d string) map[string]string { return map[string]string{filepath.Join(d, "settings.json"): front} }, 0o700, "", func(t *testing.T, d string) { moveStateOut(t, d, 0o600, true) }, billing.Local, true},
		{"state file readable by others", marked, func(d string) map[string]string { return map[string]string{filepath.Join(d, "settings.json"): front} }, 0o700, "", func(t *testing.T, d string) { moveStateOut(t, d, 0o644, false) }, billing.Local, true},
		{"state file private and regular", unmarked, func(d string) map[string]string { return map[string]string{filepath.Join(d, "settings.json"): front} }, 0o700, "", func(t *testing.T, d string) { moveStateOut(t, d, 0o600, false) }, billing.Subscription, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			acct := accountDirWith(t, tc.settings)
			if tc.record != nil {
				dir := recordRouterFronts(t, 0o700, tc.record(acct))
				if tc.rawState != "" {
					if err := os.WriteFile(filepath.Join(dir, routerPointerStateName), []byte(tc.rawState), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if tc.fix != nil {
					tc.fix(t, dir)
				}
				if err := os.Chmod(dir, tc.perm); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Chmod(dir, 0o700) })
			}
			d, unread, err := derive(acct)
			if err != nil || d.Basis != tc.want || unread != tc.unread {
				t.Fatalf("%+v unread %t %v", d, unread, err)
			}
			if unread && !strings.Contains(d.Reason, "router's state could not be read") {
				t.Fatalf("the reason does not name the router's state: %q", d.Reason)
			}
		})
	}
}

func TestAnUnpointedRouterEntryIsNotAFront(t *testing.T) {
	const front = "http://127.0.0.1:43123"
	acct := accountDirWith(t, `{"env":{"ANTHROPIC_BASE_URL":"`+front+`","_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL":"1"}}`)
	dir := recordRouterFronts(t, 0o700, nil)
	path := filepath.Join(acct, "settings.json")
	raw := `{"entries":{"` + path + `":{"path":"` + path + `","record":{"baseUrl":"` + front + `","unpointed":true}}}}`
	if err := os.WriteFile(filepath.Join(dir, routerPointerStateName), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := ReadAccountSettings(acct)
	if err != nil || s.Router != billing.NotRouterFront {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestResolveKeepsOnlyTheRoutersRecordedFront(t *testing.T) {
	const front = "http://127.0.0.1:43123"
	settings := `{"env":{"ANTHROPIC_BASE_URL":"` + front + `","_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL":"1"}}`
	router, markerOnly := accountDirWith(t, settings), accountDirWith(t, settings)
	recordRouterFronts(t, 0o700, map[string]string{filepath.Join(router, "settings.json"): front})
	route := func(id, dir string) string {
		return "  - {id: " + id + ", provider: claude-code, model: example-model, group: " + id + ", enter: headless, account_dir: " + dir + "}\n"
	}
	r, err := ParseRoutes([]byte("version: 1\nroutes:\n" + route("router-front", router) + route("marker-only", markerOnly)))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse([]byte(loopYAML("claude", "  claude:\n    workdir: /private/example/app\n    model: other-model\n", "  group: example-subscription\n")))
	if err != nil {
		t.Fatal(err)
	}
	fb, skipped := r.Resolve(cfg.Loop)
	if fb == nil || len(fb.Candidates) != 1 || fb.Candidates[0].ID != "router-front" {
		t.Fatalf("kept %+v", fb)
	}
	if len(skipped) != 1 || skipped[0].ID != "marker-only" || !strings.HasPrefix(skipped[0].Reason, BillingMismatch+": declared billing subscription, but the account directory is local") {
		t.Fatalf("left out %+v", skipped)
	}
}

func TestSettingsSwappedBetweenCheckAndOpenAreUnreadable(t *testing.T) {
	dir := accountDirWith(t, `{}`)
	other := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(other, []byte(`{"apiKeyHelper":"/private/example/print-key"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	old := openSettingsFile
	openSettingsFile = func(string) (*os.File, error) { return os.Open(other) }
	t.Cleanup(func() { openSettingsFile = old })
	if _, err := ReadAccountSettings(dir); err == nil {
		t.Fatal("a file swapped in after the check was read")
	}
}
