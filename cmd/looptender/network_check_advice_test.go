package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/netretry"
)

func TestAdviseNetworkCheck(t *testing.T) {
	const path = "/private/example-loop/looptender.yaml"
	const urlSetting = `under loop: in /private/example-loop/looptender.yaml, set network: {url: "https://HOST/"}`
	const offSetting = `set network: {check: "off"}`
	command := config.Network{Command: []string{"example-check"}}
	address := config.Network{URL: "https://check.example.com/"}
	for _, tc := range []struct {
		name       string
		found      netretry.Finding
		network    config.Network
		distrusted bool
		path       string
		status     string
		message    []string
		fix        []string
	}{
		{"reached, default target", netretry.Reached, config.Network{}, false, path, "ok",
			[]string{"reached the default target (https://api.github.com/zen) from this process"}, nil},
		{"reached, configured address", netretry.Reached, address, false, path, "ok",
			[]string{"reached the configured URL"}, nil},
		{"unreachable, default target", netretry.Unreachable, config.Network{}, false, path, "warning",
			[]string{"could not reach the default target (https://api.github.com/zen) from this process", "idle wakes, re-prompts, handoffs and fallback probes wait"},
			[]string{"an allow list", urlSetting, "your provider's API host", "let this environment reach the target", offSetting}},
		{"unreachable, configured address", netretry.Unreachable, address, false, path, "warning",
			[]string{"could not reach the configured URL"}, []string{urlSetting, offSetting}},
		{"unreachable, no path known", netretry.Unreachable, config.Network{}, false, "", "warning",
			[]string{"could not reach the default target"},
			[]string{`under loop: in the configuration, set network: {url: "https://HOST/"}`, offSetting}},
		{"unreachable, no longer believed", netretry.Unreachable, config.Network{}, true, path, "warning",
			[]string{"while the provider answered a probe", "stopped believing the check"}, []string{urlSetting}},
		{"command failed", netretry.CommandFailed, command, false, path, "warning",
			[]string{"could not reach the configured command"}, []string{urlSetting, offSetting}},
		{"redirect", netretry.Redirected, address, false, path, "warning",
			[]string{"got a redirect from the configured URL", "a captive portal answers that way"},
			[]string{"If this network needs a sign-in, complete it", "redirects are never followed", urlSetting, offSetting}},
		{"sign-in needed", netretry.SignInNeeded, config.Network{}, false, path, "warning",
			[]string{"got 511 Network Authentication Required from the default target"},
			[]string{"If this network needs a sign-in, complete it", urlSetting}},
		{"command cannot run", netretry.Inconclusive, command, false, path, "warning",
			[]string{"could not run the configured command", "Idle wakes are still sent"},
			[]string{"network.command", urlSetting, offSetting}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := adviseNetworkCheck(tc.found, tc.network, tc.distrusted, tc.path)
			if got.Status != tc.status {
				t.Errorf("status %q, want %q", got.Status, tc.status)
			}
			for _, want := range tc.message {
				if !strings.Contains(got.Message, want) {
					t.Errorf("message lacks %q: %s", want, got.Message)
				}
			}
			for _, want := range tc.fix {
				if !strings.Contains(got.Fix, want) {
					t.Errorf("fix lacks %q: %s", want, got.Fix)
				}
			}
			if tc.status == "ok" && got.Fix != "" {
				t.Errorf("a reached check has a fix: %s", got.Fix)
			}
		})
	}
}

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
