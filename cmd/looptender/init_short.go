package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

var initInputIsTerminal = func(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

var initThreadProvider = func(ctx context.Context, lookPath func(string) (string, error), thread string) (string, error) {
	cli, err := lookPath("bb")
	if err != nil {
		return "", err
	}
	run := func(ctx context.Context, cli string, args []string, env map[string]string, dir string) ([]byte, error) {
		return doctorExecBounded(ctx, cli, args, env, dir, 64*1024)
	}
	target, _, err := inspectTransferTarget(ctx, cli, thread, 10*time.Second, run)
	return target.Provider, err
}

var errInitTaskEmpty = errors.New("task must not be empty: describe the work and how to tell it is done, or name a task file")

type initPrompter struct {
	e        env
	r        *bufio.Reader
	terminal bool
}

func (p initPrompter) line(label, value string) (string, error) {
	if err := p.e.ctx.Err(); err != nil {
		return "", err
	}
	fmt.Fprintf(p.e.stdout, "%s [%s]: ", label, value)
	s, err := readInitLine(p.e.ctx, p.r)
	if err != nil {
		return "", fmt.Errorf("input ended; no setup written (use --non-interactive for scripts): %w", err)
	}
	return strings.TrimSuffix(strings.TrimSuffix(s, "\n"), "\r"), nil
}

func (p initPrompter) ask(label, value string) (string, error) {
	s, err := p.line(label, value)
	if err != nil {
		return "", err
	}
	s = strings.TrimSpace(s)
	if s == "" {
		s = value
	}
	return s, nil
}

func (p initPrompter) valid(label, value string, raw bool, check func(string) error) (string, error) {
	for {
		var s string
		var err error
		if raw {
			s, err = p.line(label, value)
		} else {
			s, err = p.ask(label, value)
		}
		if err != nil {
			return "", err
		}
		problem := check(s)
		if problem == nil {
			return s, nil
		}
		if !p.terminal {
			return "", fmt.Errorf("%w; no setup written", problem)
		}
		fmt.Fprintf(p.e.stdout, "  ! %v\n", problem)
	}
}

func (p initPrompter) agent(installed []string) (string, error) {
	fmt.Fprintln(p.e.stdout, "Which agent should looptender keep going?")
	for i, a := range installed {
		fmt.Fprintf(p.e.stdout, "  %d) %s\n", i+1, initAgentLabel(a))
	}
	def := ""
	if len(installed) == 1 {
		def = "1"
	}
	var picked string
	_, err := p.valid("Agent (number or name)", def, false, func(s string) error {
		if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= len(installed) {
			picked = installed[n-1]
			return nil
		}
		for _, a := range installed {
			if s == a {
				picked = a
				return nil
			}
		}
		return fmt.Errorf("choose a number from 1 to %d", len(installed))
	})
	return picked, err
}

func initAgentLabel(agent string) string {
	switch agent {
	case "claude":
		return "Claude Code, a new headless session (claude)"
	case "codex":
		return "Codex, a new headless session (codex)"
	case "bb":
		return "an existing BB thread (bb)"
	case "cursor":
		return "Grok Build (formerly Cursor), a new headless session (agent)"
	case "antigravity":
		return "Antigravity, a new headless session (agy)"
	}
	return agent
}

func initNameProblem(name string) error {
	if name == "" || len(name) > 64 || strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" || name[0] == '-' {
		return errors.New("name must be 1-64 lowercase letters, digits, or hyphens, starting with a letter or digit")
	}
	return nil
}

func initTaskProblem(task string) error {
	if strings.TrimSpace(task) == "" {
		return errInitTaskEmpty
	}
	return nil
}

func initRequired(what string) func(string) error {
	return func(s string) error {
		if strings.TrimSpace(s) == "" {
			return errors.New(what)
		}
		return nil
	}
}

func initProjectProblem(ctx context.Context) func(string) error {
	return func(p string) error {
		abs, err := existingDirectory(p)
		if err != nil {
			return fmt.Errorf("project: %w", err)
		}
		if _, err := state.FingerprintContext(ctx, []string{abs}); err != nil {
			return fmt.Errorf("project needs readable Git worktree metadata and an initial commit: %w; %s", err, initGitRemedyText)
		}
		return nil
	}
}

func initAgentProblem(installed []string) func(string) error {
	return func(s string) error {
		for _, a := range installed {
			if s == a {
				return nil
			}
		}
		return fmt.Errorf("agent must be one of the detected CLIs: %s", strings.Join(installed, ", "))
	}
}

func initDefaultName(project string) string {
	base := strings.ToLower(filepath.Base(project))
	var b strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_' || r == ' ' || r == '.':
			b.WriteByte('-')
		}
	}
	name := strings.Trim(b.String(), "-")
	if len(name) > 64 {
		name = strings.TrimRight(name[:64], "-")
	}
	if initNameProblem(name) != nil {
		return "my-loop"
	}
	return name
}

func collectShortInit(e env, o *initOptions, p initPrompter, installed []string, lookPath func(string) (string, error), visited map[string]bool) error {
	fmt.Fprintln(e.stdout, "Four questions at most. Everything else takes a default, shown before anything is written; looptender init --advanced asks every question.")
	if o.project == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		o.project = cwd
	}
	projectOK := initProjectProblem(e.ctx)
	if problem := projectOK(o.project); problem != nil {
		fmt.Fprintf(e.stdout, "  ! %v\n", problem)
		project, err := p.valid("Project directory", "", false, projectOK)
		if err != nil {
			return err
		}
		o.project = project
	}
	var err error
	if !visited["name"] {
		if o.name, err = p.valid("Loop name", initDefaultName(o.project), false, initNameProblem); err != nil {
			return err
		}
	}
	if o.task == "" && o.taskFile == "" {
		if o.task, err = p.valid("What should the agent do, and how will you know it is done?", "", true, initTaskProblem); err != nil {
			return err
		}
	}
	if !visited["agent"] {
		if o.agent, err = p.agent(installed); err != nil {
			return err
		}
	}
	if o.agent == "bb" {
		if err := collectShortThread(e, o, p, lookPath, visited); err != nil {
			return err
		}
	}
	if !visited["with-goal"] {
		o.withGoal = true
	}
	if o.agent == "bb" && !visited["new-thread-provider"] && len(o.fallbacks) == 0 && o.routes != config.RoutesStandard {
		o.offer = detectNewThreadOffer(e.ctx, strings.TrimSpace(o.provider), lookPath)
	}
	return nil
}

func collectShortThread(e env, o *initOptions, p initPrompter, lookPath func(string) (string, error), visited map[string]bool) error {
	threadOK := initRequired("enter the thread ID; bb status in that thread shows it")
	for {
		if !visited["thread"] {
			thread, err := p.valid("Existing BB thread ID (bb status in that thread shows it)", "", false, threadOK)
			if err != nil {
				return err
			}
			o.thread = thread
		}
		if visited["provider"] {
			return nil
		}
		provider, err := initThreadProvider(e.ctx, lookPath, o.thread)
		if err == nil {
			o.provider = provider
			fmt.Fprintf(e.stdout, "  BB found thread %s on %s.\n", o.thread, provider)
			return nil
		}
		fmt.Fprintf(e.stdout, "  ! BB could not confirm thread %s; check the ID with bb status in that thread.\n", o.thread)
		provider, err = p.ask("Its provider label, to continue without confirming (for example claude-code or codex; blank to enter the thread ID again)", "")
		if err != nil {
			return err
		}
		if provider != "" {
			o.provider = provider
			return nil
		}
		if visited["thread"] {
			return errors.New("BB could not confirm the thread given with --thread, and no provider label was given; no setup written")
		}
	}
}

func printShortInitDefaults(w io.Writer, o initOptions) {
	goal := "a goal recorded from the task"
	if !o.withGoal {
		goal = "no goal recorded"
	}
	fmt.Fprintf(w, "Defaults used: the agent's current login and configured model; no other routes; %s; a check every %s; a stall nudge after %s without progress, at most %d, at least %s apart; at most %d error re-prompts, %s apart. Change any of them with looptender init --advanced, or with the flags in looptender init -h.\n", goal, o.interval, o.stall, o.nudges, o.wake, o.reprompts, o.backoff)
}

func confirmShortInit(e env, p initPrompter) (bool, error) {
	for {
		s, err := p.ask("Create this setup? Nothing starts until you run start. (yes/no)", "")
		if err != nil {
			return false, err
		}
		switch strings.ToLower(s) {
		case "yes", "y":
			return true, nil
		case "no", "n":
			return false, nil
		}
		if !p.terminal {
			return false, nil
		}
		fmt.Fprintln(e.stdout, "  ! Answer yes or no.")
	}
}
