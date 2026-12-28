package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/nativelane"
)

const (
	bbCompletionDocs     = "See \"Which BB permission modes let a thread complete its loop\" in docs/operations.md."
	bbCompletionPlugin   = "The agent can ask through the looptender BB plugin (v0.7.0 or later) with `bb looptender complete` or `bb looptender await-user`, where its sandbox lets it reach BB; the loop's supervisor decides at its next check. "
	bbCompletionPerson   = bbCompletionPlugin + "A person can also check the work and run `looptender complete` or `looptender await-user` from an ordinary terminal; set a send limit or a deadline so a finished loop cannot run on. Looptender changes no permission mode and no sandbox. Never grant write access to the state folder. " + bbCompletionDocs
	bbSandboxedProvider  = "claude-code"
	bbSandboxSettingID   = "provider-claude-code"
	initBBPermissionTime = 5 * time.Second
)

type bbThreadPermission struct {
	Mode, Provider, Workspace string
	Sandbox                   *bool
}

func (p bbThreadPermission) limited() bool {
	return p.Mode == "accept-edits" || p.Mode == "auto"
}

func readBBThreadPermission(raw []byte, thread string, setting func() ([]byte, error)) bbThreadPermission {
	var shown struct {
		OK     *bool `json:"ok"`
		Thread *struct {
			ID       string `json:"id"`
			Provider string `json:"providerId"`
		} `json:"thread"`
		Options *struct {
			Mode string `json:"permissionMode"`
		} `json:"executionOptions"`
		Environment *struct {
			Path string `json:"path"`
		} `json:"environment"`
	}
	if json.Unmarshal(raw, &shown) != nil || (shown.OK != nil && !*shown.OK) || shown.Thread == nil || shown.Thread.ID != thread || shown.Options == nil || config.PermissionRank(shown.Options.Mode) < 0 {
		return bbThreadPermission{}
	}
	p := bbThreadPermission{Mode: shown.Options.Mode, Provider: shown.Thread.Provider}
	if shown.Environment != nil {
		p.Workspace = shown.Environment.Path
	}
	if !p.limited() || p.Provider != bbSandboxedProvider {
		return p
	}
	out, err := setting()
	if err != nil {
		return p
	}
	var settings struct {
		OK     *bool `json:"ok"`
		Values struct {
			Sandbox *bool `json:"sandboxEnabled"`
		} `json:"values"`
	}
	if json.Unmarshal(out, &settings) == nil && (settings.OK == nil || *settings.OK) {
		p.Sandbox = settings.Values.Sandbox
	}
	return p
}

func bbSandboxSettingArgs() []string {
	return []string{"plugin", "config", bbSandboxSettingID, "--json"}
}

func bbCompletionOutlook(p bbThreadPermission, stateDir string) (status, message, fix string) {
	const ask = "whether its agent can mark the loop complete or ask for a person is unknown"
	reported := "BB reports the permission mode " + p.Mode + " for this thread's latest turn"
	switch {
	case p.Mode == "":
		return "unavailable", "BB did not report a permission mode this build knows for this thread, so " + ask + ".", bbCompletionPerson
	case !p.limited():
		return "ok", reported + ". BB's own sandbox does not apply in that mode, so the agent is expected to be able to run `looptender complete` and `looptender await-user`. The provider's own sandbox settings were not read.", ""
	case filepath.IsAbs(p.Workspace) && folderHolds(p.Workspace, stateDir):
		return "unavailable", "The loop's state folder is inside the folder this thread works in, where the agent can also change the loop's stops, pauses and holds, so the thread's permission mode was not judged.", "Keep the state folder outside the project."
	case p.Provider != bbSandboxedProvider:
		return "unavailable", reported + ". How that mode limits this provider's commands is not known here, so " + ask + ".", bbCompletionPerson
	case p.Sandbox == nil:
		return "unavailable", reported + ". BB did not report whether its Claude Code sandbox is on, so " + ask + ". When it is on, it is expected to refuse the loop's state folder.", bbCompletionPerson
	case !*p.Sandbox:
		return "unavailable", reported + ", with BB's Claude Code sandbox off. Claude Code's own approvals and sandbox settings then decide, and they were not read, so " + ask + ".", bbCompletionPerson
	}
	return "warning", reported + ", with BB's Claude Code sandbox on. That sandbox is expected to refuse the loop's state folder, so unless a command is approved to run outside it, the agent cannot run `looptender complete` or `looptender await-user` itself. If it does not ask through the BB plugin either, a finished loop keeps sending turns.", bbCompletionPerson
}

func doctorBBCompletion(r *doctorReport, id string, p bbThreadPermission, stateDir string, offline bool) {
	status, message, fix := bbCompletionOutlook(p, stateDir)
	if offline {
		status, message, fix = "unavailable", "BB was not asked for this thread's permission mode in offline mode, so whether its agent can mark the loop complete or ask for a person is unknown.", bbCompletionDocs
	}
	r.add("agent."+id+".completion", status, message, fix)
}

var initBBPermission = func(ctx context.Context, cli, thread string) bbThreadPermission {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, initBBPermissionTime)
	defer cancel()
	out, err := doctorExec(ctx, cli, []string{"thread", "show", thread, "--json"}, nil, "")
	if err != nil {
		return bbThreadPermission{}
	}
	return readBBThreadPermission(out, thread, func() ([]byte, error) {
		return doctorExec(ctx, cli, bbSandboxSettingArgs(), nil, "")
	})
}

func initBBCompletionNotice(ctx context.Context, a config.Agent, stateDir string, scripted bool) string {
	if a.BB == nil || a.BB.Thread == "" {
		return ""
	}
	if scripted {
		return "Scripted setup does not ask BB for this thread's permission mode, so whether its agent can mark the loop complete or ask for a person is unknown. Run doctor to check it. " + bbCompletionDocs
	}
	status, message, fix := bbCompletionOutlook(initBBPermission(ctx, a.BB.CLI, a.BB.Thread), stateDir)
	if status == "ok" {
		return ""
	}
	return message + " " + fix
}

func deniedLockName(dir string, err error) string {
	switch {
	case lockOpenDenied(dir, lock.Control, err):
		return "control lock"
	case lockOpenDenied(dir, lock.Tick, err):
		return "check lock"
	}
	return ""
}

func reportLockDenied(e env, cmd, name string) int {
	const (
		why   = "A likely reason is a sandbox around this session's commands that refuses writes outside its own folders. "
		never = " Never grant write access to the state folder."
	)
	plugin := ""
	if transferThreadID.MatchString(os.Getenv("BB_THREAD_ID")) && os.Getenv(nativelane.EnvLaneID) == "" {
		plugin = "From this BB thread, run bb looptender " + cmd + " [--note TEXT] instead: the looptender BB plugin (v0.7.0 or later) leaves a request, and the loop's supervisor decides it at its next check. If that does not work either: "
	}
	if cmd == "await-user" {
		e.errf("await-user request failed (permission denied opening the %s), so no hold was recorded or requested. %s%sCheck looptender status for this loop before assuming a hold or retrying. Report the failure to the person and ask your question in this conversation; the person can run looptender await-user or looptender pause for this loop from an ordinary terminal.%s", name, why, plugin, never)
	} else {
		e.errf("complete failed (permission denied opening the %s), so the loop is not marked complete and nothing was requested. %s%sCheck looptender status for this loop before retrying. Report the failure to the person: they can check the work and run looptender complete for this loop from an ordinary terminal.%s", name, why, plugin, never)
	}
	return exitFailed
}
