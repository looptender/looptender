package main

import (
	"runtime"
	"strings"

	"github.com/looptender/looptender/internal/billingenv"
	"github.com/looptender/looptender/internal/config"
)

const routingNotice = " Requests from this route's turns go to that endpoint. With no key or token set, the signed-in subscription is still used, and the endpoint sees its requests. Only the name is shown."

const removedNote = " Only the name is shown. A metered or local route takes its key from its own account directory instead (docs/api-routes.md)."

const serviceEnvironmentNote = " A daemon started from this environment has the variable, and a service started by launchd or systemd has it only if its service manager does."

type billingSource struct {
	daemon   map[string]bool
	fallback string
}

func billingSourceFor(d daemonStatus) billingSource {
	switch {
	case d.State == "responsive" && d.billingRecorded:
		names := make(map[string]bool, len(d.inheritedBilling))
		for _, name := range d.inheritedBilling {
			names[name] = true
		}
		return billingSource{daemon: names}
	case d.State == "responsive":
		return billingSource{fallback: "The running supervisor's build does not report which billing variables it inherited, so doctor checked its own environment instead."}
	case d.State == "skipped":
		return billingSource{fallback: "With --offline, doctor did not ask the running supervisor which billing variables it inherited, so it checked its own environment instead."}
	default:
		return billingSource{fallback: "No running supervisor answered, so doctor checked its own environment instead of the supervisor's."}
	}
}

func doctorBillingEnvironment(r *doctorReport, id string, a config.Agent, lookup func(string) (string, bool), src billingSource) {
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
		removed := a.Claude != nil && !v.Routing
		check := "agent." + id + ".environment." + strings.ToLower(v.Name)
		if value, set := routeEnv[v.Name]; set {
			if strings.TrimSpace(value) == "" {
				continue
			}
			if v.Routing {
				r.add(check, "ok", "This route's env sets "+v.Name+"."+routingNotice, "")
			} else {
				r.add(check, "warning", "This route's env sets "+v.Name+", so its headless "+provider+" turns may be "+v.Effect+" Only the name is shown.", "Remove "+v.Name+" from the route's env if the route is meant to use the subscription.")
			}
			continue
		}
		value, inDoctor := lookup(v.Name)
		inDoctor = inDoctor && strings.TrimSpace(value) != ""
		if src.daemon != nil {
			switch {
			case src.daemon[v.Name] && removed:
				r.add(check, "ok", "The running supervisor inherited "+v.Name+" when it started. Looptender removes it from the environment of this route's headless "+provider+" turns and checks, so they are not "+v.Effect+removedNote, "")
			case src.daemon[v.Name] && v.Routing:
				r.add(check, "ok", "The running supervisor inherited "+v.Name+" when it started, and a headless "+provider+" turn inherits the supervisor's environment."+routingNotice, "")
			case src.daemon[v.Name]:
				r.add(check, "warning", "The running supervisor inherited "+v.Name+" when it started. A headless "+provider+" turn inherits the supervisor's environment, so turns on this route may be "+v.Effect+" Only the name is shown.", inheritedFix(v.Name))
			case inDoctor:
				r.add(check, "ok", v.Name+" is set in the environment doctor runs in, but the running supervisor did not inherit it when it started, so turns the running supervisor starts do not get it. A looptender tick run from that environment would pass it to its turn. Only the name is shown.", "")
			}
			continue
		}
		if !inDoctor {
			continue
		}
		if v.Routing {
			r.add(check, "ok", v.Name+" is set in the environment doctor runs in, and a headless "+provider+" turn inherits the supervisor's environment. "+src.fallback+routingNotice, "")
			continue
		}
		if removed {
			r.add(check, "ok", v.Name+" is set in the environment doctor runs in. Looptender removes it from the environment of this route's headless "+provider+" turns and checks, so they are not "+v.Effect+removedNote+" "+src.fallback, "")
			continue
		}
		r.add(check, "warning", v.Name+" is set in the environment doctor runs in. A headless "+provider+" turn inherits the supervisor's environment, so turns on this route may be "+v.Effect+" Only the name is shown. "+src.fallback+serviceEnvironmentNote, inheritedFix(v.Name))
	}
}

func inheritedFix(name string) string { return inheritedFixFor(runtime.GOOS, name) }

func inheritedFixFor(goos, name string) string {
	if goos == "windows" {
		return "Remove " + name + " where you start supervision (Remove-Item Env:" + name + " in PowerShell, before looptender start --background in the same window). If a new window has it again, remove it from your user or system environment variables in Windows settings, or from your PowerShell profile. Then restart supervision. Doctor changes nothing."
	}
	return "Unset " + name + " where you start supervision (unset " + name + " before looptender start --background). If supervision runs as a service, first remove it from the service manager's environment (launchctl unsetenv " + name + " on macOS; systemctl --user unset-environment " + name + " on Linux, and from ~/.config/environment.d if it is set there, or it returns at the next login). Then restart supervision. Doctor changes nothing."
}

func doctorAccountBilling(r *doctorReport, id string, a config.Agent) {
	b, ok := config.CheckAccountBilling(a)
	if !ok {
		return
	}
	check := "agent." + id + ".billing"
	switch {
	case b.Unreadable:
		r.add(check, "warning", "The account directory's settings.json could not be read, so this route's billing ("+string(b.Declared)+") was not compared with it; the route is used as declared.", "Make settings.json in the account directory readable by you, or remove it.")
	case b.Refused():
		r.add(check, "warning", "This route's billing does not match its account directory: "+b.Check.Problem+". Only names and the base URL's host were read.", "Declare the billing the account directory has (docs/api-routes.md), or fix its settings.json.")
	default:
		r.add(check, "ok", "Billing "+string(b.Declared)+", matching the account directory ("+string(b.Check.Derived.Basis)+billingHostText(b.Check.Derived.Host)+").", "")
	}
}

func doctorBillingLeftOut(r *doctorReport, cfg *config.Config) {
	for _, s := range billingLeftOut(cfg) {
		if !strings.HasPrefix(s.Reason, config.BillingMismatch) {
			r.add("routes."+s.ID+".billing", "warning", "Route "+s.ID+" is left out of this loop's order: "+s.Reason+".", "Allow the route with ceilings, or remove it (docs/api-routes.md#allow-a-metered-route).")
			continue
		}
		r.add("routes."+s.ID+".billing", "warning", "Route "+s.ID+" is left out of this loop's order: "+strings.TrimPrefix(s.Reason, config.BillingMismatch+": ")+". Only names and the base URL's host were read.", "Declare the billing the account directory has (docs/api-routes.md), or fix its settings.json.")
	}
	for _, name := range credentialLikeEnv(cfg) {
		r.add("config.env."+strings.ToLower(name), "warning", name+" looks like a credential in a Looptender file. Only the name is shown.", "Keep keys in the agent program's own store or a keychain helper (docs/api-routes.md#the-key).")
	}
}
