package main

import (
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
