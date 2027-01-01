package main

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

const unknownErrorsShown = 5

type unknownErrorsStatus struct {
	State   string                    `json:"state"`
	Dropped int64                     `json:"dropped,omitempty"`
	Kinds   []state.UnknownErrorEntry `json:"kinds,omitempty"`
}

func unknownErrorsOf(stateDir string) *unknownErrorsStatus {
	u, err := state.LoadUnknownErrors(stateDir)
	if err != nil {
		return &unknownErrorsStatus{State: "unreadable"}
	}
	if len(u.Kinds) == 0 {
		return nil
	}
	kinds := slices.Clone(u.Kinds)
	slices.SortStableFunc(kinds, func(a, b state.UnknownErrorEntry) int { return b.LastAt.Compare(a.LastAt) })
	return &unknownErrorsStatus{State: "recorded", Dropped: u.Dropped, Kinds: kinds}
}

func unknownErrorText(e state.UnknownErrorEntry) string {
	app := e.App
	if e.Provider != "" && e.Provider != e.App {
		app += " (" + e.Provider + ")"
	}
	if e.Version != "" {
		app += " " + e.Version
	}
	var fields []string
	add := func(name, value string) {
		if value != "" {
			fields = append(fields, name+" "+value)
		}
	}
	add("type", e.Type)
	add("code", e.Code)
	if e.HTTPStatus != 0 {
		add("HTTP status", fmt.Sprint(e.HTTPStatus))
	}
	if e.ExitCode != nil {
		add("exit code", fmt.Sprint(*e.ExitCode))
	}
	if len(fields) == 0 {
		fields = []string{"no code given"}
	}
	seen := "seen once, " + when(e.LastAt)
	if e.Count > 1 {
		seen = fmt.Sprintf("seen %d times, first %s, last %s", e.Count, when(e.FirstAt), when(e.LastAt))
	}
	return app + ": " + strings.Join(fields, ", ") + "; " + seen
}

func unknownErrorCopy(app string) string {
	if app == "bb" {
		return "To copy the full message, open the loop's thread in BB and find the failed turn."
	}
	return "To copy the full message, open the session in the agent's own program and find the failed turn; looptender open shows how, where it can."
}

func printUnknownErrors(w io.Writer, s *unknownErrorsStatus) {
	if s == nil {
		return
	}
	if s.State == "unreadable" {
		fmt.Fprintln(w, "unknown errors: the record could not be read; "+state.UnknownErrorsName+" is left as it is and nothing is counted")
		return
	}
	fmt.Fprintln(w, "unknown errors (codes only; the message is not kept):")
	for i, e := range s.Kinds {
		if i == unknownErrorsShown {
			fmt.Fprintf(w, "  %d more in status --json\n", len(s.Kinds)-i)
			break
		}
		fmt.Fprintln(w, "  "+unknownErrorText(e))
	}
	fmt.Fprintln(w, "  "+unknownErrorCopy(s.Kinds[0].App))
}

func tickAppVersion(ctx context.Context, agent config.Agent) string {
	return appVersionBy(ctx, agent, doctorExec)
}

func appVersionBy(ctx context.Context, a config.Agent, run doctorRun) string {
	var cli, workdir string
	var env map[string]string
	switch {
	case a.BB != nil:
		cli = a.BB.CLI
		if cli == "" {
			cli = "bb"
		}
	case a.Claude != nil:
		cli, workdir, env = a.Claude.CLI, a.Claude.Workdir, a.Claude.Env
	case a.Codex != nil:
		cli, workdir, env = a.Codex.CLI, a.Codex.Workdir, a.Codex.Env
	case a.Cursor != nil:
		cli, workdir, env = a.Cursor.CLI, a.Cursor.Workdir, a.Cursor.Env
	case a.Antigravity != nil:
		cli, workdir, env = a.Antigravity.CLI, a.Antigravity.Workdir, a.Antigravity.Env
	}
	if cli == "" {
		return ""
	}
	path, err := exec.LookPath(cli)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := run(ctx, path, []string{"--version"}, env, workdir)
	if err != nil {
		return ""
	}
	return doctorAgentVersion(a.Adapter, out)
}
