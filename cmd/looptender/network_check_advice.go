package main

import (
	"context"
	"fmt"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/netretry"
)

type networkCheckAdvice struct {
	Status  string
	Message string
	Fix     string
}

func networkCheckTarget(n config.Network) string {
	switch {
	case len(n.Command) > 0:
		return "the configured command"
	case n.URL != "":
		return "the configured URL"
	}
	return "the default target (" + netretry.DefaultURL + ")"
}

func networkCheckSetting(cfgPath string) string {
	where := "under loop: in the configuration"
	if cfgPath != "" {
		where = "under loop: in " + cfgPath
	}
	return fmt.Sprintf("%s, set network: {url: \"https://HOST/\"} to an address this environment can reach and that answers a GET itself (your provider's API host, for example)", where)
}

const networkCheckOffSetting = "set network: {check: \"off\"} to act without checking"

func adviseNetworkCheck(found netretry.Finding, n config.Network, distrusted bool, cfgPath string) networkCheckAdvice {
	target := networkCheckTarget(n)
	advice := networkCheckAdvice{Status: "warning"}
	switch found {
	case netretry.Reached:
		advice.Status = "ok"
		advice.Message = fmt.Sprintf("The connectivity check reached %s from this process.", target)
	case netretry.Redirected, netretry.SignInNeeded:
		what := "a redirect"
		if found == netretry.SignInNeeded {
			what = "511 Network Authentication Required"
		}
		advice.Message = fmt.Sprintf("The connectivity check got %s from %s, which it reads as offline: a captive portal answers that way. While it does, idle wakes, re-prompts, handoffs, nudges and fallback probes wait.", what, target)
		advice.Fix = fmt.Sprintf("If this network needs a sign-in, complete it. If the target itself always redirects (redirects are never followed): %s, or %s.", networkCheckSetting(cfgPath), networkCheckOffSetting)
	case netretry.Inconclusive:
		advice.Message = fmt.Sprintf("The connectivity check could not run %s from this process. Idle wakes are still sent; re-prompts, handoffs, nudges and fallback probes wait.", target)
		advice.Fix = fmt.Sprintf("Give network.command a command this environment can run, or: %s, or %s.", networkCheckSetting(cfgPath), networkCheckOffSetting)
	default:
		advice.Message = fmt.Sprintf("The connectivity check could not reach %s from this process; while it fails, idle wakes, re-prompts, handoffs and fallback probes wait.", target)
		if distrusted {
			advice.Message = fmt.Sprintf("The connectivity check could not reach %s, while the provider answered a probe: the loop has stopped believing the check for the current outage.", target)
		}
		advice.Fix = fmt.Sprintf("If the network is working, this machine or this environment cannot reach the check's target (an allow list, a proxy, a DNS filter, a TLS-inspecting gateway). To fix it: %s, or let this environment reach the target, or %s.", networkCheckSetting(cfgPath), networkCheckOffSetting)
	}
	return advice
}

func initNetworkCheck(ctx context.Context, l config.Loop, cfgPath string) *networkCheckAdvice {
	timeout := l.NetworkCheckTimeout()
	if timeout == 0 {
		return nil
	}
	found := netretry.Probe{URL: l.Network.URL, Command: l.Network.Command, Timeout: timeout}.Check(ctx)
	advice := adviseNetworkCheck(found, l.Network, false, cfgPath)
	return &advice
}

func warnInitNetworkCheck(e env, advice *networkCheckAdvice) {
	if advice == nil || advice.Status == "ok" {
		return
	}
	e.errf("warning: this loop cannot wake its agent from here yet. %s %s", advice.Message, advice.Fix)
}
