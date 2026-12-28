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
	"github.com/looptender/looptender/internal/userdir"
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

var errInitTerminalBlind = errors.New("this terminal cannot report input that was typed or pasted ahead, so the four-question setup cannot be confirmed safely here; no setup written. Run looptender init --advanced, or give the answers as flags with --non-interactive (see looptender init -h)")

var errInitTaskLines = errors.New("more input arrived with the task: either the task was pasted as more than one line, or later answers were typed ahead before their questions; setup reads one line per question and cannot tell which, so it stopped; no setup written. Run init again and answer each question after it appears, with the task on one line, or put the task in a file and give --task-file")

var errInitTerminalStops = errors.New("this terminal cannot report whether more input is waiting, so setup stops at a refused answer instead of asking again; no setup written. Run init again with a usable answer, or give the answers as flags with --non-interactive (see looptender init -h)")

var errInitTypedAhead = errors.New("an answer was refused while more input was already waiting, as when answers are typed ahead or sent by a script, so setup stopped instead of reading them as answers to other questions; no setup written (answers piped on stdin get the full question list, and --non-interactive takes them as flags)")

type initPrompter struct {
	e        env
	r        *bufio.Reader
	terminal bool
	tty      *os.File
}

func (p initPrompter) pending() bool {
	if p.r.Buffered() > 0 {
		return true
	}
	if p.tty == nil {
		return false
	}
	n, ok := initTTYPending(p.tty)
	return !ok || n > 0
}

func (p initPrompter) canSeeTypedAhead() bool {
	if p.tty == nil {
		return true
	}
	_, ok := initTTYPending(p.tty)
	return ok
}

func (p initPrompter) flush() bool {
	_, _ = p.r.Discard(p.r.Buffered())
	if p.tty == nil {
		return true
	}
	return initTTYFlush(p.tty)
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
		if errors.Is(problem, errInitTaskLines) {
			p.flush()
			return "", problem
		}
		if !p.terminal {
			return "", fmt.Errorf("%w; no setup written", problem)
		}
		if !p.canSeeTypedAhead() {
			return "", fmt.Errorf("%v: %w", problem, errInitTerminalStops)
		}
		if p.pending() {
			return "", fmt.Errorf("%v: %w", problem, errInitTypedAhead)
		}
		fmt.Fprintf(p.e.stdout, "  ! %v\n", problem)
		var suggestion initSuggestion
		if errors.As(problem, &suggestion) {
			value = suggestion.value
		}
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

type initSuggestion struct {
	problem error
	value   string
}

func (s initSuggestion) Error() string { return s.problem.Error() + "; try " + s.value }
func (s initSuggestion) Unwrap() error { return s.problem }

func initNameValid(name string) bool {
	return name != "" && len(name) <= 64 && strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789-") == "" && name[0] != '-'
}

func initNameProblem(name string) error {
	if initNameValid(name) {
		return nil
	}
	problem := errors.New("name must be 1-64 lowercase letters, digits, or hyphens, starting with a letter or digit")
	if suggested := initCorrectedName(name); suggested != "" {
		return initSuggestion{problem, suggested}
	}
	return problem
}

func initCorrectedName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_' || r == ' ' || r == '.':
			b.WriteByte('-')
		}
	}
	corrected := strings.Trim(b.String(), "-")
	if len(corrected) > 64 {
		corrected = strings.TrimRight(corrected[:64], "-")
	}
	return corrected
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
	if name := initCorrectedName(filepath.Base(project)); name != "" {
		return name
	}
	return "my-loop"
}

func collectShortInit(e env, o *initOptions, p initPrompter, installed []string, lookPath func(string) (string, error), visited map[string]bool) error {
	if !p.canSeeTypedAhead() {
		return errInitTerminalBlind
	}
	fmt.Fprintln(e.stdout, "Four questions: a name, the task, the agent and then, for a BB thread, its ID or, for a headless Claude Code or Codex agent, whether it may change files. One more comes only when this directory is not a Git checkout with a commit, or when BB cannot confirm the thread; for a BB thread you are also asked whether to bring its context into project memory. Everything else takes a default, shown before anything is written; looptender init --advanced asks every question.")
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
		nameOK := initNameProblem
		if !visited["directory"] {
			nameOK = initNewNameProblem
		}
		if o.name, err = p.valid("Loop name", initDefaultName(o.project), false, nameOK); err != nil {
			return err
		}
	}
	if o.task == "" && o.taskFile == "" {
		if o.task, err = p.valid("What should the agent do, and how will you know it is done?", "", true, func(s string) error {
			if p.pending() {
				return errInitTaskLines
			}
			return initTaskProblem(s)
		}); err != nil {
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
		if err := initAskContextImport(e.ctx, o, lookPath, visited, p.ask, e.stdout); err != nil {
			return err
		}
	}
	if !visited["with-goal"] {
		o.withGoal = true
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

func shortInitDefaults(o initOptions) []string {
	var used []string
	if o.account == "" && o.accountEntry == nil && o.accountID == "" {
		used = append(used, "the agent's current login")
	}
	if o.model == "" && o.agent != "bb" {
		used = append(used, "the model its CLI is configured with")
	}
	if len(o.fallbacks) == 0 && o.routes != config.RoutesStandard && (o.newThread.Provider == "" || o.newThread.Provider == "none") {
		if o.agent == "bb" {
			used = append(used, "no other routes and no takeover by a new conversation")
		} else {
			used = append(used, "no other routes")
		}
	}
	if !o.goalGiven {
		used = append(used, "a goal recorded from the task")
	}
	if !o.limitsGiven {
		used = append(used, fmt.Sprintf("a check every %s; a stall nudge after %s without progress, at most %d, at least %s apart; at most %d error re-prompts, %s apart", o.interval, o.stall, o.nudges, o.wake, o.reprompts, o.backoff))
	}
	return used
}

func printShortInitDefaults(w io.Writer, o initOptions) {
	used := shortInitDefaults(o)
	if len(used) == 0 {
		return
	}
	fmt.Fprintf(w, "Defaults used: %s. Change any of them with looptender init --advanced, or with the flags in looptender init -h.\n", strings.Join(used, "; "))
}

func initNewNameProblem(name string) error {
	if err := initNameProblem(name); err != nil {
		var suggestion initSuggestion
		if errors.As(err, &suggestion) && initNewNameProblem(suggestion.value) != nil {
			return suggestion.problem
		}
		return err
	}
	dir, err := userdir.Config("loops", name)
	if err != nil {
		return nil
	}
	if _, err := os.Lstat(dir); err == nil {
		return fmt.Errorf("a loop named %s is already set up in %s; choose another name", name, dir)
	}
	return nil
}

func confirmShortInit(e env, p initPrompter, name string) (bool, error) {
	if !p.flush() || !p.canSeeTypedAhead() {
		return false, errInitTerminalBlind
	}
	s, err := p.ask(fmt.Sprintf("To create this setup, type its name, %s (anything else cancels; nothing starts until you run start)", name), "")
	if err != nil {
		return false, err
	}
	return s == name, nil
}
