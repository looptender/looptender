package main

import (
	"strings"

	"github.com/looptender/looptender/internal/billingenv"
	"github.com/looptender/looptender/internal/config"
)

const routingNotice = " Requests from this route's turns go to that endpoint. With no key or token set, the signed-in subscription is still used, and the endpoint sees its requests. Only the name is shown."

func doctorBillingEnvironment(r *doctorReport, id string, a config.Agent, lookup func(string) (string, bool)) {
	var provider string
	var vars []billingenv.Variable
	var routeEnv map[string]string
	switch {
	case a.Claude != nil:
		provider, vars, routeEnv = "Claude Code", billingenv.Claude, a.Claude.Env
	case a.Codex != nil:
		provider, vars, routeEnv = "Codex", billingenv.Codex, a.Codex.Env
	default:
		return
	}
	for _, v := range vars {
		check := "agent." + id + ".environment." + strings.ToLower(v.Name)
		value, set := routeEnv[v.Name]
		fromRoute := set
		if !set {
			value, set = lookup(v.Name)
		}
		if !set || strings.TrimSpace(value) == "" {
			continue
		}
		switch {
		case v.Routing && fromRoute:
			r.add(check, "ok", "This route's env sets "+v.Name+"."+routingNotice, "")
		case v.Routing:
			r.add(check, "ok", v.Name+" is set in the environment doctor runs in, and a headless "+provider+" turn inherits the supervisor's environment."+routingNotice, "")
		case fromRoute:
			r.add(check, "warning", "This route's env sets "+v.Name+", so its headless "+provider+" turns may be "+v.Effect+" Only the name is shown.", "Remove "+v.Name+" from the route's env if the route is meant to use the subscription.")
		default:
			r.add(check, "warning", v.Name+" is set in the environment doctor runs in. A headless "+provider+" turn inherits the supervisor's environment, so turns on this route may be "+v.Effect+" Only the name is shown. Doctor cannot read the running daemon's environment: a daemon started from this environment has the variable, and a service started by launchd or systemd has it only if its service manager does.", inheritedFix(v.Name))
		}
	}
}

func inheritedFix(name string) string {
	return "Unset " + name + " where you start supervision (unset " + name + " before looptender start --background). If supervision runs as a service, first remove it from the service manager's environment (launchctl unsetenv " + name + " on macOS; systemctl --user unset-environment " + name + " on Linux, and from ~/.config/environment.d if it is set there, or it returns at the next login). Then restart supervision. Doctor changes nothing."
}
