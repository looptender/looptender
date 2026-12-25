//go:build unix

package main

import (
	"regexp"
	"strings"
	"testing"
)

func TestDockLoopRoutesUIStaticInvariants(t *testing.T) {
	js := dockUIText(t, "dock.js")
	css := dockUIText(t, "dock.css")
	help := dockUIText(t, "routes-help.html")

	if strings.Contains(help, "\u2014") {
		t.Error("routes-help.html contains an em dash")
	}
	if !strings.Contains(help, "Enable") && !strings.Contains(help, "--allow-changes") {
		t.Error("routes-help.html missing panel mode documentation")
	}
	for _, fn := range []string{"loopRouteRequest", "loopRouteAddForm", "loopRouteManagePanel", "loopRouteOwnPanel", "loopRouteMgmtPanel", "loopRouteFlowBox", "loopRouteFeedbackCard"} {
		body := funcBody(t, js, fn)
		if strings.Contains(body, "\u2014") {
			t.Errorf("%s contains an em dash", fn)
		}
		if regexp.MustCompile(`\b(?:node|nodes)\b`).MatchString(body) {
			t.Errorf("%s uses forbidden word node/nodes", fn)
		}
	}
	flowBody := funcBody(t, js, "loopRouteFlowBox")
	if strings.Contains(flowBody, `"models"`) {
		t.Error("loopRouteFlowBox triggers models lookup on render/open")
	}
	fbBody := funcBody(t, js, "loopRouteFeedbackCard")
	if !strings.Contains(fbBody, `loopRouteRequest("confirm", { op: opName, loop: l.key }`) {
		t.Error("confirm payload does not match strict { op, loop } contract")
	}
	reqBody := funcBody(t, js, "loopRouteRequest")
	for _, tok := range []string{"editorSeq", "reqSeq", "modelSeq", "unresolvedSave"} {
		if !strings.Contains(reqBody, tok) && !strings.Contains(js, tok) {
			t.Errorf("dock.js missing lifetime/reconciliation guard %q", tok)
		}
	}
	for _, tok := range []string{"loop-route-details", "How headless routes and limit labels work", "Policy and verification details", "loopRoutePartitionLines"} {
		if !strings.Contains(js, tok) {
			t.Errorf("dock.js missing P1 progressive disclosure element %q", tok)
		}
	}
	if !strings.Contains(js, `el("details", "how-advanced")`) || !strings.Contains(js, `Terminal commands (advanced)`) {
		t.Error("dock.js missing collapsed Terminal commands (advanced) wrapper")
	}
	if !strings.Contains(css, ".loop-route-bar") || !strings.Contains(css, ".how-advanced") || !strings.Contains(css, ".loop-route-details") || !strings.Contains(css, ".loop-route-result.is-reconciled") {
		t.Error("dock.css missing per-loop route editor styles")
	}
}
