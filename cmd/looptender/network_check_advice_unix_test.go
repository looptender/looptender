//go:build unix

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestInitNamesAnUnreachableConnectivityCheck(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "probed")
	probe := "touch " + marker + "; exit "
	const warning = "warning: this loop cannot wake its agent from here yet. The connectivity check could not reach the default target (https://api.github.com/zen) from this process"
	for _, tc := range []struct {
		name          string
		exit          string
		extra         []string
		probed, warns bool
	}{
		{"unreachable", "1", nil, true, true},
		{"reachable", "0", nil, true, false},
		{"unreachable, dry run", "1", []string{"--dry-run"}, false, false},
		{"unreachable, JSON", "1", []string{"--json"}, true, true},
		{"reachable, JSON", "0", []string{"--json"}, true, false},
		{"unreachable, JSON dry run", "1", []string{"--json", "--dry-run"}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			os.Remove(marker)
			t.Setenv("LOOPTENDER_NET_PROBE", probe+tc.exit)
			f := newSetupFixture(t)
			code, out, errOut := f.run(t, append(f.args(), tc.extra...), "")
			if code != exitOK {
				t.Fatalf("%d: %s %s", code, out, errOut)
			}
			if _, err := os.Stat(marker); (err == nil) != tc.probed {
				t.Fatalf("the connectivity check ran=%t, want %t", err == nil, tc.probed)
			}
			path := filepath.Join(f.destination, config.FileName)
			setting := `under loop: in ` + path + `, set network: {url: "https://HOST/"}`
			if got := strings.Contains(errOut, warning); got != tc.warns {
				t.Fatalf("warned=%t, want %t: %s", got, tc.warns, errOut)
			}
			if tc.warns && (!strings.Contains(errOut, setting) || !strings.Contains(errOut, `set network: {check: "off"}`)) {
				t.Fatalf("the warning does not name the setting: %s", errOut)
			}
			if len(tc.extra) > 0 && tc.extra[0] == "--json" && (strings.Contains(out, "networkCheck") || !json.Valid([]byte(out))) {
				t.Fatalf("the JSON result changed or is not JSON: %s", out)
			}
		})
	}
}

func TestDoctorNamesTheSettingForAnUnreachableCheck(t *testing.T) {
	t.Setenv("LOOPTENDER_NET_PROBE", "exit 1")
	f := newFixture(t)
	networkConfig(t, f, "")
	_, out, _ := f.run("doctor", "--json")
	i := strings.Index(out, `"network.check"`)
	if i < 0 {
		t.Fatalf("doctor has no network.check:\n%s", out)
	}
	got := out[i:min(len(out), i+1400)]
	for _, want := range []string{`set network: {url: \"https://HOST/\"}`, `keepgoing.yaml, set network: {url`, `set network: {check: \"off\"}`, "an allow list"} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in:\n%s", want, got)
		}
	}
}

func TestInitWritesTheConnectivityCheckItIsGiven(t *testing.T) {
	var asked atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer up.Close()
	down := httptest.NewServer(http.NotFoundHandler())
	gone := down.URL
	down.Close()
	marker := filepath.Join(t.TempDir(), "probed")
	t.Setenv("LOOPTENDER_NET_PROBE", "touch "+marker+"; exit 1")
	const warning = "warning: this loop cannot wake its agent from here yet."
	for _, tc := range []struct {
		name        string
		extra       []string
		url, check  string
		asked       int32
		line        string
		warns       bool
		created     bool
		previewOnly bool
	}{
		{name: "an address that answers", extra: []string{"--network-url", up.URL}, url: up.URL, check: "on", asked: 1,
			line: "Connectivity check: asks " + up.URL + " before a wake (--network-url)", created: true},
		{name: "an address that does not answer", extra: []string{"--network-url", gone}, url: gone, check: "on",
			line: "Connectivity check: asks " + gone, warns: true, created: true},
		{name: "the check off", extra: []string{"--no-network-check"}, check: "off",
			line: "Connectivity check: off (--no-network-check)", created: true},
		{name: "a preview", extra: []string{"--network-url", up.URL, "--dry-run"}, line: "Connectivity check: asks " + up.URL, previewOnly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			asked.Store(0)
			os.Remove(marker)
			f := newSetupFixture(t)
			code, out, errOut := f.run(t, append(f.args(), tc.extra...), "")
			if code != exitOK {
				t.Fatalf("%d: %s %s", code, out, errOut)
			}
			if !strings.Contains(out, tc.line) {
				t.Errorf("the summary lacks %q: %s", tc.line, out)
			}
			if got := asked.Load(); got != tc.asked {
				t.Errorf("the address was asked %d times, want %d", got, tc.asked)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Error("the default check ran although the flags replace it")
			}
			if got := strings.Contains(errOut, warning); got != tc.warns {
				t.Errorf("warned=%t, want %t: %s", got, tc.warns, errOut)
			}
			if tc.warns && !strings.Contains(errOut, "could not reach the configured URL") {
				t.Errorf("the warning does not name the configured URL: %s", errOut)
			}
			path := filepath.Join(f.destination, config.FileName)
			if tc.previewOnly {
				if _, err := os.Stat(path); err == nil {
					t.Fatal("a preview wrote the configuration")
				}
				return
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Loop.Network.URL != tc.url || cfg.Loop.Network.Check != tc.check || len(cfg.Loop.Network.Command) != 0 {
				t.Errorf("loop.network is %+v, want url %q and check %q", cfg.Loop.Network, tc.url, tc.check)
			}
		})
	}
}

func TestInitWithoutTheFlagsWritesNoNetworkSetting(t *testing.T) {
	t.Setenv("LOOPTENDER_NET_PROBE", "exit 0")
	f := newSetupFixture(t)
	code, out, errOut := f.run(t, f.args(), "")
	if code != exitOK {
		t.Fatalf("%d: %s %s", code, out, errOut)
	}
	if strings.Contains(out, "Connectivity check:") {
		t.Errorf("the summary names a connectivity check nobody set: %s", out)
	}
	written, err := os.ReadFile(filepath.Join(f.destination, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(written), "network") {
		t.Errorf("the configuration has a network setting nobody asked for:\n%s", written)
	}
}

func TestInitRefusesAConnectivityCheckItCannotWrite(t *testing.T) {
	t.Setenv("LOOPTENDER_NET_PROBE", "exit 0")
	for _, tc := range []struct {
		name    string
		extra   []string
		message string
	}{
		{"both flags", []string{"--network-url", "https://api.example.com/", "--no-network-check"}, "--network-url and --no-network-check exclude each other"},
		{"no scheme", []string{"--network-url", "api.example.com"}, "--network-url must be an http or https URL with a host"},
		{"another scheme", []string{"--network-url", "ftp://api.example.com/"}, "--network-url must be an http or https URL with a host"},
		{"no host", []string{"--network-url", "https://"}, "--network-url must be an http or https URL with a host"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSetupFixture(t)
			code, out, errOut := f.run(t, append(f.args(), tc.extra...), "")
			if code == exitOK || !strings.Contains(errOut, tc.message) {
				t.Fatalf("%d: %s %s", code, out, errOut)
			}
			if _, err := os.Stat(f.destination); err == nil {
				t.Fatal("a refused setup created its directory")
			}
		})
	}
	t.Run("an observed session", func(t *testing.T) {
		f := newSetupFixture(t)
		code, out, errOut := f.run(t, []string{"--non-interactive", "--agent", "sessionpipe", "--session", "claude-code:12345678-1234-4123-8123-123456789abc",
			"--directory", f.destination, "--no-network-check"}, "")
		if code != exitUsage || !strings.Contains(errOut, "do not apply to --agent sessionpipe") {
			t.Fatalf("%d: %s %s", code, out, errOut)
		}
		if _, err := os.Stat(f.destination); err == nil {
			t.Fatal("a refused setup created its directory")
		}
	})
}
