package main

import (
	"os"
	"strings"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
)

func doctorCursorVersion(r *doctorReport, id, version string) {
	if runner.CursorInspectedVersions[version] {
		r.add(id, "ok", "CLI version: "+version+". Its status command and print-mode stream are the ones keepgoing's Grok Build support was inspected against and walked through live once on macOS.", "")
		return
	}
	r.add(id, "warning", "CLI version: "+version+". This is not a version keepgoing's Grok Build support was inspected against, so its status and stream formats are unverified.", "Review docs/cursor.md for the inspected versions before unattended use.")
}

func doctorGrokBinaryVersion(raw []byte) string {
	line := strings.TrimSpace(string(raw))
	if !grokVersionPattern.MatchString(line) {
		return ""
	}
	if v := config.CursorTurnVersion(line); v != "" {
		return v
	}
	return strings.Join(strings.Fields(line)[:2], " ")
}

func doctorCursorGrokBinaryVersion(r *doctorReport, id, version string, listed []string) {
	freshStart := " A turn this build fails before startup (exit 1, no output) is not followed by a new conversation unless the build is listed in cursor.fresh_start_versions."
	if !config.ValidCursorTurnVersion(version) {
		freshStart = " Its version answer reported no build, so no version is recorded with a turn, nothing can be listed in cursor.fresh_start_versions, and a turn it fails before startup (exit 1, no output) is not followed by a new conversation."
	} else if runner.CursorFreshStartVersion(version, listed) {
		freshStart = " A turn this build fails before startup (exit 1, no output) may be followed by a new conversation."
	}
	r.add(id, "warning", "CLI version: "+version+"."+freshStart+" This executable is the Grok binary, not the agent CLI keepgoing's print-mode Grok Build support was inspected against, so its print-mode stream is unverified and its status command does not exist.", "Review docs/cursor.md: cursor.transport: acp with cli: grok is the transport built for this binary.")
}

func doctorCursorModels(configured string) string {
	const base = "The Grok Build CLI lists models only as human-readable text, which is not parsed. "
	if configured == "" {
		return base + "No model is configured, so turns use Grok Build's own default, which is not checked."
	}
	return base + "The configured model is passed to each turn but is not checked against the account, and a turn reports only a display name."
}

func doctorCursorEnvCredential(overrides map[string]string) bool {
	for _, key := range []string{"CURSOR_API_KEY", "CURSOR_AUTH_TOKEN"} {
		if _, ok := overrides[key]; ok {
			return true
		}
		if os.Getenv(key) != "" {
			return true
		}
	}
	return false
}

func doctorCursorLogin(r *doctorReport, id string, raw []byte, cmdErr error) {
	const fix = "Check authentication with Grok Build's own status and login commands; doctor never signs in or out."
	reply := parseCursorLogin(raw)
	if !reply.recognizedShape || cmdErr != nil {
		r.add(id, "unavailable", loginUnverified, fix)
		return
	}
	switch {
	case reply.Status == "authenticated" && reply.Authenticated && reply.AccessToken && reply.RefreshToken:
		if reply.HasIdentity {
			r.add(id, "ok", "Grok Build reports a signed-in account and returned its identity, which is not displayed. Model access, quota and whether a turn will be accepted were not tested.", "")
			return
		}
		r.add(id, "unavailable", "Grok Build has stored credentials but did not return an account identity, so the login is not confirmed.", fix)
		return
	case (reply.Status == "unauthenticated" || reply.Status == "partially-authenticated") && !reply.Authenticated:
		r.add(id, "unavailable", "Grok Build's status reply indicates no usable stored login for this environment and working directory. This reply shape has not been observed from a real CLI, so it is not confirmed.", fix)
		return
	}
	r.add(id, "unavailable", loginUnverified, fix)
}

const grokACPNotice = "Grok Build (formerly Cursor) runs through ACP (`grok agent --no-leader stdio`) in a separate conversation. Experimental. Looptender never signs in: when Grok Build says it needs a sign-in, the loop holds for a person. JSON-RPC -32003 is a rate limit only when Grok Build advertises ACP's quota capability or its own retry state in that turn says rate_limited; otherwise it is unknown. A rate limit with no reset time moves to a confirmed fallback, or gets one re-prompt and then holds the loop for a person; a refusal never moves work; every other failure is unknown. Permission requests, plan approvals and questions Grok Build sends as requests hold the loop for a person; a question asked only in message text cannot be distinguished from a returned turn. Quota, reset times and the model catalog are not read."

func doctorGrokACPLogin(r *doctorReport, id string, a config.Agent, env map[string]string) {
	if a.Cursor.Authenticate {
		r.add(id+".authenticate", "warning", grokAuthenticateNoEffect, "Remove cursor.authenticate from the configuration.")
	}
	fix := "To sign in, run " + grokLoginCommand(a) + " in a terminal of your own; only a person starts a sign-in."
	if runner.GrokStoredLogin(env) {
		r.add(id, "unavailable", "A stored Grok Build login file exists for this GROK_HOME. Only its presence was checked, not whether the login works. If Grok Build says it needs a sign-in, the loop holds for a person.", fix)
		return
	}
	r.add(id, "unavailable", "No stored Grok Build login file was found for this GROK_HOME. If Grok Build says it needs a sign-in, the loop holds for a person.", fix)
}
