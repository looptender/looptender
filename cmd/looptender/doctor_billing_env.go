package main

import (
	"strings"

	"github.com/looptender/looptender/internal/config"
)

type billingVariable struct {
	name    string
	effect  string
	routing bool
}

const providerSwitchValue = " Any non-empty value is reported; whether Claude Code treats 0 or false as off for this switch is not documented."

var claudeBillingVariables = []billingVariable{
	{name: "CLAUDE_CODE_USE_BEDROCK", effect: "billed through Amazon Bedrock instead of the signed-in subscription." + providerSwitchValue},
	{name: "CLAUDE_CODE_USE_VERTEX", effect: "billed through Google Cloud's Agent Platform instead of the signed-in subscription." + providerSwitchValue},
	{name: "CLAUDE_CODE_USE_FOUNDRY", effect: "billed through Microsoft Foundry instead of the signed-in subscription." + providerSwitchValue},
	{name: "CLAUDE_CODE_USE_ANTHROPIC_AWS", effect: "billed through Claude Platform on AWS instead of the signed-in subscription." + providerSwitchValue},
	{name: "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", effect: "billed through Claude Models on Google Cloud instead of the signed-in subscription." + providerSwitchValue},
	{name: "CLAUDE_CODE_USE_MANTLE", effect: "billed through the Amazon Bedrock Mantle endpoint instead of the signed-in subscription." + providerSwitchValue},
	{name: "ANTHROPIC_AUTH_TOKEN", effect: "billed to that token instead of the signed-in subscription."},
	{name: "ANTHROPIC_API_KEY", effect: "billed to that key instead of the signed-in subscription."},
	{name: "ANTHROPIC_PROFILE", effect: "billed to that Anthropic profile instead of the signed-in subscription."},
	{name: "ANTHROPIC_BASE_URL", routing: true},
}

var codexBillingVariables = []billingVariable{
	{name: "CODEX_API_KEY", effect: "billed to that key instead of the signed-in subscription."},
}

const routingNotice = " Requests from this route's turns go to that endpoint. With no key or token set, the signed-in subscription is still used, and the endpoint sees its requests. Only the name is shown."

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
		value, set := routeEnv[v.name]
		fromRoute := set
		if !set {
			value, set = lookup(v.name)
		}
		if !set || strings.TrimSpace(value) == "" {
			continue
		}
		switch {
		case v.routing && fromRoute:
			r.add(check, "ok", "This route's env sets "+v.name+"."+routingNotice, "")
		case v.routing:
			r.add(check, "ok", v.name+" is set in the environment doctor runs in, and a headless "+provider+" turn inherits the supervisor's environment."+routingNotice, "")
		case fromRoute:
			r.add(check, "warning", "This route's env sets "+v.name+", so its headless "+provider+" turns may be "+v.effect+" Only the name is shown.", "Remove "+v.name+" from the route's env if the route is meant to use the subscription.")
		default:
			r.add(check, "warning", v.name+" is set in the environment doctor runs in. A headless "+provider+" turn inherits the supervisor's environment, so turns on this route may be "+v.effect+" Only the name is shown. Doctor cannot read the running daemon's environment: a daemon started from this environment has the variable, and a service started by launchd or systemd has it only if its service manager does.", inheritedFix(v.name))
		}
	}
}

func inheritedFix(name string) string {
	return "Unset " + name + " where you start supervision (unset " + name + " before looptender start --background). If supervision runs as a service, first remove it from the service manager's environment (launchctl unsetenv " + name + " on macOS; systemctl --user unset-environment " + name + " on Linux, and from ~/.config/environment.d if it is set there, or it returns at the next login). Then restart supervision. Doctor changes nothing."
}
