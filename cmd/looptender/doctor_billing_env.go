package main

import (
	"strings"

	"github.com/looptender/looptender/internal/config"
)

type billingVariable struct {
	name   string
	effect string
}

var claudeBillingVariables = []billingVariable{
	{"CLAUDE_CODE_USE_BEDROCK", "billed through Amazon Bedrock instead of the signed-in subscription"},
	{"CLAUDE_CODE_USE_VERTEX", "billed through Google Vertex AI instead of the signed-in subscription"},
	{"CLAUDE_CODE_USE_FOUNDRY", "billed through Microsoft Foundry instead of the signed-in subscription"},
	{"ANTHROPIC_AUTH_TOKEN", "billed to that token instead of the signed-in subscription"},
	{"ANTHROPIC_API_KEY", "billed to that key instead of the signed-in subscription"},
	{"ANTHROPIC_BASE_URL", "sent to that endpoint instead of Anthropic's API, where the signed-in subscription may not apply"},
}

var codexBillingVariables = []billingVariable{
	{"CODEX_API_KEY", "billed to that key instead of the signed-in subscription"},
}

const billingEnvServiceFix = " If supervision runs as a service, remove it from the service manager's environment as well (launchctl unsetenv on macOS, systemctl --user unset-environment on Linux). Doctor changes nothing."

func doctorBillingEnvironment(r *doctorReport, id string, a config.Agent, lookup func(string) (string, bool)) {
	var provider string
	var vars []billingVariable
	var routeEnv map[string]string
	switch {
	case a.Claude != nil:
		provider, vars, routeEnv = "Claude Code", claudeBillingVariables, a.Claude.Env
	case a.Codex != nil:
		provider, vars, routeEnv = "Codex", codexBillingVariables, a.Codex.Env
	default:
		return
	}
	for _, v := range vars {
		check := "agent." + id + ".environment." + strings.ToLower(v.name)
		if value, set := routeEnv[v.name]; set {
			if strings.TrimSpace(value) != "" {
				r.add(check, "warning", "This route's env sets "+v.name+", so its headless "+provider+" turns may be "+v.effect+". Only the name is shown.", "Remove "+v.name+" from the route's env if the route is meant to use the subscription.")
			}
			continue
		}
		if value, set := lookup(v.name); set && strings.TrimSpace(value) != "" {
			r.add(check, "warning", v.name+" is set in the environment doctor runs in. A headless "+provider+" turn inherits the supervisor's environment, so turns on this route may be "+v.effect+". Only the name is shown. Doctor cannot read the running daemon's environment: a daemon started from this environment has the variable, and a service started by launchd or systemd has it only if its service manager does.", "Unset "+v.name+" where you start supervision (unset "+v.name+" before looptender start --background), then restart supervision."+billingEnvServiceFix)
		}
	}
}
