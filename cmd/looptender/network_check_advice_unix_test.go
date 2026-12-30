//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
