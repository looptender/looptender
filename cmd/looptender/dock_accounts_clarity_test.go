//go:build unix

package main

import (
	"regexp"
	"strings"
	"testing"
)

func TestDockAccountsClarityStaticInvariants(t *testing.T) {
	js := dockUIText(t, "dock.js")
	css := dockUIText(t, "dock.css")
	help := dockUIText(t, "routes-help.html")

	if strings.Contains(help, "\u2014") {
		t.Error("routes-help.html contains an em dash")
	}
	for _, want := range []string{"Manage Account in Studio", "looptender studio --allow-changes", "changes nothing"} {
		if !strings.Contains(help, want) {
			t.Errorf("routes-help.html missing %q", want)
		}
	}

	newHelpers := []string{
		"panelAccountMode",
		"accountNeedsSelectionReview",
		"accountProviderLabel",
		"accountConnectUnsupportedNote",
		"openAccountMgmtPanel",
		"closeAccountMgmtPanel",
		"renderAccountMgmtPanel",
		"failedCheckLine",
		"accountQuotaBox",
	}
	for _, fn := range newHelpers {
		body := funcBody(t, js, fn)
		if strings.Contains(body, "\u2014") {
			t.Errorf("%s contains an em dash", fn)
		}
		if regexp.MustCompile(`\b(?:node|nodes)\b`).MatchString(body) {
			t.Errorf("%s uses forbidden word node/nodes", fn)
		}
		if strings.Contains(strings.ToLower(body), "panel server") {
			t.Errorf("%s uses forbidden phrase panel server", fn)
		}
	}

	accountsBody := funcBody(t, js, "renderAccounts")
	if regexp.MustCompile(`\b(?:node|nodes)\b`).MatchString(accountsBody) {
		t.Error("renderAccounts uses forbidden word node/nodes")
	}
	if strings.Contains(strings.ToLower(accountsBody), "panel server") {
		t.Error("renderAccounts uses forbidden phrase panel server")
	}
	for _, tok := range []string{
		"acct-mode-bar",
		"acct-help-fold",
		"acct-details",
		"acct-cli-fold",
		"How to reconnect",
		"How to review",
		"Open Full mode",
	} {
		if !strings.Contains(accountsBody, tok) && !strings.Contains(js, tok) {
			t.Errorf("dock.js missing Accounts clarity token %q", tok)
		}
	}

	for _, sel := range []string{".acct-mode-bar", ".acct-mgmt-panel", ".acct-help-fold", ".acct-details"} {
		if !strings.Contains(css, sel) {
			t.Errorf("dock.css missing %q", sel)
		}
	}
	fcIdx := strings.LastIndex(css, "@media (forced-colors: active)")
	if fcIdx < 0 || !strings.Contains(css[fcIdx:], ".acct-mgmt-panel") || !strings.Contains(css[fcIdx:], ".acct-mode-bar") {
		t.Error("dock.css missing forced-colors rules for Accounts mode bar and management panel")
	}
}
