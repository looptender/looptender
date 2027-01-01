package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/acpregistry"
	"github.com/looptender/looptender/internal/config"
)

const initACPNotice = "Generic ACP runs as a standalone stdio loop with a pinned command. Existing login and permissions are inherited; permission requests and questions sent as ACP forms hold the loop for a person, and a question asked only in message text cannot be distinguished from a returned turn. Fallbacks and switch-back need an agent that advertises the ACP quota capability; without it no usage limit is recognized, so the loop neither hands off at a limit nor switches back. Timing is unavailable. Looptender never downloads or auto-installs ACP agents. Generic ACP is fixture-tested only."

func initACPFlagsGiven(visited map[string]bool) bool {
	return visited["acp-command"] || visited["acp-arg"] || visited["acp-registry"] || visited["acp-agent"]
}

func validateInitACPFlags(o initOptions, visited map[string]bool) error {
	if o.agent != "acp" {
		if initACPFlagsGiven(visited) {
			return errors.New("--acp-command, --acp-arg, --acp-registry, and --acp-agent apply only to --agent acp")
		}
		return nil
	}
	hasCommand := visited["acp-command"] || strings.TrimSpace(o.acpCommand) != ""
	hasArg := visited["acp-arg"] || len(o.acpArgs) > 0
	hasRegistry := visited["acp-registry"] || strings.TrimSpace(o.acpRegistry) != ""
	hasAgent := visited["acp-agent"] || strings.TrimSpace(o.acpAgent) != ""
	if (hasCommand || hasArg) && (hasRegistry || hasAgent) {
		return errors.New("choose either --acp-command (with optional --acp-arg) or --acp-registry with --acp-agent, not both")
	}
	if hasArg && !hasCommand {
		return errors.New("--acp-arg requires --acp-command")
	}
	if hasRegistry != hasAgent {
		return errors.New("--acp-registry and --acp-agent must be given together")
	}
	if !hasCommand && !hasRegistry {
		return errors.New("--agent acp requires either --acp-command <executable> or --acp-registry <file> --acp-agent <id>")
	}
	if o.account != "" || o.accountID != "" || o.accountEntry != nil {
		return errors.New("acp does not support --account-dir or --account; existing ACP agent login and environment are inherited")
	}
	if o.model != "" && !config.ValidACPOption(o.model) {
		return errors.New("--model for --agent acp must be one value the agent offers for its model option: at most 128 bytes with no spaces or control characters")
	}
	return nil
}

func initACPAgent(o initOptions, lookPath func(string) (string, error)) (config.Agent, error) {
	group := strings.TrimSpace(o.group)
	if strings.Trim(group, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_.") != "" {
		return config.Agent{}, errors.New("quota group labels may contain only letters, digits, hyphens, underscores, and dots")
	}
	if group == "" {
		group = "acp"
	}
	var cmd []string
	var env map[string]string
	if strings.TrimSpace(o.acpRegistry) != "" {
		cat, err := acpregistry.LoadFile(o.acpRegistry)
		if err != nil {
			return config.Agent{}, err
		}
		entry, ok := cat.Find(o.acpAgent)
		if !ok {
			return config.Agent{}, fmt.Errorf("agent %q not found in ACP registry file %s", o.acpAgent, o.acpRegistry)
		}
		resolved, err := acpregistry.ResolveInstalled(entry, runtime.GOOS, runtime.GOARCH, lookPath)
		if err != nil {
			return config.Agent{}, err
		}
		absExec, err := filepath.Abs(resolved.Command[0])
		if err != nil {
			return config.Agent{}, err
		}
		cmd = make([]string, len(resolved.Command))
		cmd[0] = absExec
		copy(cmd[1:], resolved.Command[1:])
		env = resolved.Env
	} else {
		rawExec := strings.TrimSpace(o.acpCommand)
		if rawExec == "" {
			return config.Agent{}, errors.New("--acp-command must be a non-empty executable name or path")
		}
		if !utf8.ValidString(rawExec) || strings.IndexFunc(rawExec, unicode.IsControl) >= 0 {
			return config.Agent{}, errors.New("--acp-command must be valid UTF-8 with no control characters")
		}
		resolved, err := lookPath(rawExec)
		if err != nil {
			return config.Agent{}, fmt.Errorf("ACP executable %q not found on PATH or not executable; Looptender never downloads or auto-installs ACP agents", rawExec)
		}
		absExec, err := filepath.Abs(resolved)
		if err != nil {
			return config.Agent{}, err
		}
		cmd = make([]string, 0, 1+len(o.acpArgs))
		cmd = append(cmd, absExec)
		for i, arg := range o.acpArgs {
			if arg == "" {
				return config.Agent{}, fmt.Errorf("--acp-arg[%d] must be non-empty", i)
			}
			if !utf8.ValidString(arg) || strings.IndexFunc(arg, unicode.IsControl) >= 0 {
				return config.Agent{}, fmt.Errorf("--acp-arg[%d] must be valid UTF-8 with no control characters", i)
			}
			cmd = append(cmd, arg)
		}
	}
	return config.Agent{
		Adapter:  "acp",
		Provider: "acp",
		Group:    group,
		ACP: &config.ACPConfig{
			Command: cmd,
			Workdir: o.project,
			Env:     env,
			Model:   o.model,
		},
	}, nil
}
