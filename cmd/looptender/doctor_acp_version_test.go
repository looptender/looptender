package main

import (
	"os"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/probe"
)

func TestACPVersionFinding(t *testing.T) {
	claude, codex := "@agentclientprotocol/claude-agent-acp", "@agentclientprotocol/codex-acp"
	for name, tc := range map[string]struct {
		agent, version string
		status, says   string
	}{
		"claude at the floor":            {claude, "0.117.1", "ok", "claude-agent-acp 0.117.1, at or above the minimum, 0.117.1"},
		"claude above the floor":         {claude, "0.120.1", "ok", "at or above"},
		"claude next major":              {claude, "1.0.0", "ok", "at or above"},
		"claude patch below":             {claude, "0.117.0", "error", "below the minimum, 0.117.1"},
		"claude minor below":             {claude, "0.99.9", "error", "below the minimum"},
		"codex at the floor":             {codex, "2.14.0", "ok", "codex-acp 2.14.0, at or above the minimum, 2.14.0"},
		"codex above the floor":          {codex, "2.18.0", "ok", "at or above"},
		"codex minor compared as number": {codex, "2.9.12", "error", "below the minimum, 2.14.0"},
		"codex major below":              {codex, "1.99.0", "error", "below the minimum"},
		"prerelease above the floor":     {codex, "2.19.0-preview.3", "unavailable", "not comparable"},
		"prerelease of the floor":        {claude, "0.117.1-rc.1", "unavailable", "not comparable"},
		"build metadata":                 {codex, "2.14.0+build.5", "unavailable", "not comparable"},
		"leading v":                      {codex, "v2.14.0", "unavailable", "not comparable"},
		"two parts":                      {codex, "2.14", "unavailable", "not comparable"},
		"leading zero":                   {codex, "2.014.0", "unavailable", "not comparable"},
		"oversized number":               {codex, "2.99999999999999999999.0", "unavailable", "not comparable"},
		"words":                          {claude, "latest", "unavailable", "not comparable"},
		"no version":                     {claude, "", "unavailable", "without a version"},
		"archived codex":                 {"codex-acp", "0.16.0", "error", "archived codex-acp adapter"},
		"archived codex prerelease":      {"codex-acp", "0.9.0-beta", "error", "archived codex-acp adapter"},
		"unscoped codex, later version":  {"codex-acp", "2.18.0", "unavailable", "not one Looptender keeps a minimum version for"},
		"unscoped codex, no version":     {"codex-acp", "", "unavailable", "not one Looptender keeps a minimum version for"},
		"unscoped claude":                {"claude-agent-acp", "0.1.0", "unavailable", "not one Looptender keeps a minimum version for"},
		"another scope":                  {"@example/codex-acp", "0.1.0", "unavailable", "not one Looptender keeps a minimum version for"},
		"name in another case":           {"@AgentClientProtocol/codex-acp", "0.1.0", "unavailable", "not one Looptender keeps a minimum version for"},
		"another agent":                  {"example-acp-agent", "1.2.3", "unavailable", "not one Looptender keeps a minimum version for"},
		"no name":                        {"", "", "unavailable", "did not name itself"},
		"version without a name":         {"", "9.9.9", "unavailable", "did not name itself"},
	} {
		t.Run(name, func(t *testing.T) {
			status, message, fix := acpVersionFinding(tc.agent, tc.version)
			if status != tc.status || !strings.Contains(message, tc.says) {
				t.Fatalf("acpVersionFinding(%q, %q) = %s: %s", tc.agent, tc.version, status, message)
			}
			if (status == "error") != (fix != "") {
				t.Fatalf("status %s with fix %q", status, fix)
			}
			if status == "error" && !strings.Contains(fix, "never installs") {
				t.Fatalf("fix = %q", fix)
			}
		})
	}
}

func TestDoctorACPReportsTheMinimumVersion(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		agent, version string
		status         string
		fails          bool
	}{
		"at the floor":     {"@agentclientprotocol/codex-acp", "2.14.0", "ok", false},
		"below the floor":  {"@agentclientprotocol/claude-agent-acp", "0.116.0", "error", true},
		"archived adapter": {"codex-acp", "0.16.0", "error", true},
		"prerelease":       {"@agentclientprotocol/codex-acp", "2.19.0-preview.3", "unavailable", false},
		"another agent":    {"example-acp-agent", "0.0.1", "unavailable", false},
		"no agent info":    {"", "", "unavailable", false},
	} {
		t.Run(name, func(t *testing.T) {
			f := acpDoctorFixture(t, []string{self, "--stdio"}, t.TempDir(), nil)
			stubDoctorACPCapabilities(t, probe.ACPCapabilities{ProtocolVersion: 1, Resume: true, Quota: true, AgentName: tc.agent, AgentVersion: tc.version}, nil)
			code, report, raw := f.run(t, successfulDoctorRun)
			if (code != 0) != tc.fails {
				t.Fatalf("doctor exited %d: %s", code, raw)
			}
			if c := doctorCheckByID(t, report, "agent.primary.minimum_version"); c.Status != tc.status {
				t.Fatalf("agent.primary.minimum_version = %+v", c)
			}
		})
	}
}

func TestDoctorACPComparesNoVersionWithoutAHandshake(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		caps probe.ACPCapabilities
		err  error
	}{
		"failed handshake": {probe.ACPCapabilities{}, probe.ErrACPTimedOut},
		"another protocol": {probe.ACPCapabilities{ProtocolVersion: 2, Resume: true, AgentName: "codex-acp", AgentVersion: "0.16.0"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := acpDoctorFixture(t, []string{self, "--stdio"}, t.TempDir(), nil)
			stubDoctorACPCapabilities(t, tc.caps, tc.err)
			_, report, raw := f.run(t, successfulDoctorRun)
			for _, c := range report.Checks {
				if c.ID == "agent.primary.minimum_version" {
					t.Fatalf("a version finding without a version 1 handshake: %s", raw)
				}
			}
		})
	}
}
