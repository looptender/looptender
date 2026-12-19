package main

import (
	"os"
	"os/exec"
	"strings"

	"github.com/looptender/looptender/internal/config"
)

func doctorACP(r *doctorReport, prefix string, acp *config.ACPConfig) {
	if len(acp.Command) == 0 || strings.TrimSpace(acp.Command[0]) == "" {
		r.add(prefix+".cli", "error", "Configured ACP executable is missing.", "Set acp.command[0] to an installed ACP executable name or path. Looptender never downloads or auto-installs ACP agents.")
	} else if resolved, err := exec.LookPath(acp.Command[0]); err != nil {
		r.add(prefix+".cli", "error", "Configured ACP executable is missing or not executable.", "Install the ACP agent yourself or correct acp.command[0] and the scheduler PATH. Looptender never downloads or auto-installs ACP agents.")
	} else if info, statErr := os.Stat(resolved); statErr != nil || info.IsDir() {
		r.add(prefix+".cli", "error", "Configured ACP executable is missing or not executable.", "Install the ACP agent yourself or correct acp.command[0] and the scheduler PATH. Looptender never downloads or auto-installs ACP agents.")
	} else {
		r.add(prefix+".cli", "ok", "Configured ACP executable resolves to an executable. It was not run.", "")
	}
	if info, err := os.Stat(acp.Workdir); err != nil || !info.IsDir() {
		r.add(prefix+".workdir", "error", "The ACP agent's working directory is missing or not a directory, so no turn can start there.", "Create it or correct acp.workdir; doctor does not create it.")
	} else {
		r.add(prefix+".workdir", "ok", "The ACP agent's working directory exists.", "")
	}
	r.add(prefix+".account", "unavailable", "ACP agent login and quota are inherited from the environment; doctor does not invoke the agent or display environment variable values.", "")
	r.add(prefix+".capabilities", "unavailable", initACPNotice, "Review docs/configuration.md and docs/setup.md before running unattended loops.")
}
