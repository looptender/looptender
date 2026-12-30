package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

var doctorACPCapabilities = probe.ReadACPCapabilities

func doctorACP(ctx context.Context, r *doctorReport, prefix string, acp *config.ACPConfig, offline bool, timeout time.Duration) {
	runnable := false
	resolved := ""
	if len(acp.Command) == 0 || strings.TrimSpace(acp.Command[0]) == "" {
		r.add(prefix+".cli", "error", "Configured ACP executable is missing.", "Set acp.command[0] to an installed ACP executable name or path. Looptender never downloads or auto-installs ACP agents.")
	} else if path, err := exec.LookPath(acp.Command[0]); err != nil {
		r.add(prefix+".cli", "error", "Configured ACP executable is missing or not executable.", "Install the ACP agent yourself or correct acp.command[0] and the scheduler PATH. Looptender never downloads or auto-installs ACP agents.")
	} else if info, statErr := os.Stat(path); statErr != nil || info.IsDir() {
		r.add(prefix+".cli", "error", "Configured ACP executable is missing or not executable.", "Install the ACP agent yourself or correct acp.command[0] and the scheduler PATH. Looptender never downloads or auto-installs ACP agents.")
	} else {
		runnable, resolved = true, path
	}
	workdir := false
	if info, err := os.Stat(acp.Workdir); err != nil || !info.IsDir() {
		r.add(prefix+".workdir", "error", "The ACP agent's working directory is missing or not a directory, so no turn can start there.", "Create it or correct acp.workdir; doctor does not create it.")
	} else {
		workdir = true
	}
	handshake := runnable && workdir && !offline && !fromAgentSession()
	if runnable {
		if handshake {
			r.add(prefix+".cli", "ok", "Configured ACP executable resolves to an executable.", "")
		} else {
			r.add(prefix+".cli", "ok", "Configured ACP executable resolves to an executable. It was not run.", "")
		}
	}
	if workdir {
		r.add(prefix+".workdir", "ok", "The ACP agent's working directory exists.", "")
	}
	switch {
	case handshake:
		command := append([]string{resolved}, acp.Command[1:]...)
		doctorACPHandshake(ctx, r, prefix, command, acp.Env, acp.Workdir, timeout)
	case runnable && workdir && offline:
		r.add(prefix+".handshake", "unavailable", "The ACP capability check starts the agent and was not run (--offline).", "")
	case runnable && workdir:
		r.add(prefix+".handshake", "unavailable", "The ACP capability check starts the agent, so doctor runs it only for a person. This session carries a BB thread or supervisor marker (a cooperative check), so it was not run.", "Run looptender doctor from an ordinary terminal.")
	}
	r.add(prefix+".account", "unavailable", "ACP agent login and quota are inherited from the environment; doctor does not sign in, read usage or display environment variable values.", "")
	r.add(prefix+".capabilities", "unavailable", initACPNotice, "Review docs/configuration.md and docs/setup.md before running unattended loops.")
}

func doctorACPHandshake(ctx context.Context, r *doctorReport, prefix string, command []string, env map[string]string, workdir string, timeout time.Duration) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	caps, err := doctorACPCapabilities(callCtx, command, env, workdir)
	id := prefix + ".handshake"
	switch {
	case errors.Is(err, probe.ErrACPNotRunnable):
		r.add(id, "error", "The ACP agent could not be started.", "Run the configured command yourself in acp.workdir and correct acp.command.")
		return
	case errors.Is(err, probe.ErrACPTimedOut):
		r.add(id, "error", fmt.Sprintf("The ACP agent did not answer initialize within %s.", timeout), "Check that the command speaks ACP over stdio (many agents need an argument such as --stdio or acp), or raise --timeout.")
		return
	case errors.Is(err, probe.ErrACPAuthRequired):
		r.add(id, "error", "The ACP agent answered initialize with authentication required (-32000).", "Sign in with the agent's own tool; Looptender never signs in.")
		return
	case err != nil:
		r.add(id, "error", "The ACP agent's answer to initialize was missing or malformed.", "Check that the command speaks ACP over stdio and prints nothing else on stdout.")
		return
	}
	agent := ""
	if caps.AgentName != "" {
		agent = ", from " + caps.AgentName
		if caps.AgentVersion != "" {
			agent += " " + caps.AgentVersion
		}
	}
	if caps.ProtocolVersion != 1 {
		r.add(id, "error", fmt.Sprintf("The ACP agent answered initialize with protocol version %d%s. Looptender speaks version 1 only, so every turn would fail.", caps.ProtocolVersion, agent), "Use an agent version that accepts ACP protocol version 1.")
		return
	}
	r.add(id, "ok", fmt.Sprintf("The ACP agent answered initialize with protocol version 1%s. No session was opened and no prompt was sent.", agent), "")
	switch {
	case caps.Resume:
		r.add(prefix+".sessions", "ok", "The agent advertises session/resume, so later turns resume the saved session.", "")
	case caps.LoadSession:
		r.add(prefix+".sessions", "ok", "The agent advertises loadSession and not session/resume, so later turns reopen the saved session with session/load, which replays the conversation before the prompt.", "")
	default:
		r.add(prefix+".sessions", "error", "The agent advertises neither session/resume nor loadSession, so Looptender cannot continue a conversation with it: every turn fails as unknown after initialize, before a session is opened.", "Use an agent, version or argument that advertises agentCapabilities.sessionCapabilities.resume or agentCapabilities.loadSession.")
	}
	versionStatus, versionMessage, versionFix := acpVersionFinding(caps.AgentName, caps.AgentVersion)
	r.add(prefix+".minimum_version", versionStatus, versionMessage, versionFix)
	if caps.Quota {
		r.add(prefix+".quota", "ok", "The agent advertises the ACP quota capability, so -32003 answering a prompt is recognized as a usage limit.", "")
	} else {
		r.add(prefix+".quota", "warning", "The agent does not advertise the ACP quota capability, so no usage limit is recognized: the loop neither hands off at a limit nor switches back.", "")
	}
}

func doctorACPFallbackUse(r *doctorReport, id string, candidates int) {
	quota := "agent." + id + ".quota"
	missing := false
	for _, c := range r.Checks {
		if c.ID == quota && c.Status == "warning" {
			missing = true
		}
	}
	if !missing {
		return
	}
	fix := "Use an agent, version or argument that advertises agentCapabilities.quota."
	switch {
	case id != state.Primary:
		r.insertAfter(quota, doctorCheck{"agent." + id + ".fallback_use", "warning", "This fallback candidate is never chosen automatically: without the quota capability its acp probe reports unknown, and unknown never selects a route. A person can still move the loop to it.", fix + ""})
	case candidates > 0:
		r.insertAfter(quota, doctorCheck{"agent." + id + ".fallback_use", "warning", fmt.Sprintf("This loop has %d enabled fallback candidate(s) outside this route's quota group, but its first route recognizes no usage limit, so the loop never hands off to them at a limit and never switches back.", candidates), fix + " Until then a limit on this route is an unknown error."})
	}
}
