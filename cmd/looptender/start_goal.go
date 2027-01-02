package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/userdir"
)

type startGoalOptions struct {
	goal, agent, project, name string
	readOnly, foreground       bool
}

const startGoalNotPerson = "start --goal refused, nothing changed: this would start a loop's first session, which only a person may do, after reading a review. Run the same command from an ordinary terminal outside BB, with no supervised-loop marker. This check is cooperative."

const startGoalNoTerminal = "start --goal refused, nothing changed: its review is answered by typing yes after it is shown, which needs a terminal that can report and discard input typed ahead. macOS and Linux terminals can. Elsewhere, set the loop up with looptender init --non-interactive --goal-file FILE and start it with looptender start -c"

type startGoalReview struct {
	name, goal, project string
	goalBytes           int64
	cfg                 *config.Config
	permissions         []string
	notices             []string
	message             string
	appended            string
	progress            string
	foreground          bool
}

func startFromGoal(e env, o startGoalOptions, input io.Reader, lookPath func(string) (string, error)) int {
	goal, info, err := startGoalFile(o.goal)
	if err != nil {
		e.errf("start --goal: %v; nothing changed", err)
		return exitUsage
	}
	project, err := startGoalProject(e.ctx, o.project, goal)
	if err != nil {
		e.errf("start --goal: %v; nothing changed", err)
		return exitUsage
	}
	name := o.name
	if name == "" {
		name = startGoalName(project, goal)
	}
	if err := initNameProblem(name); err != nil {
		e.errf("start --goal: --name: %v; nothing changed", err)
		return exitUsage
	}
	dir, err := userdir.Config("loops", name)
	if err != nil {
		e.errf("start --goal: the folder for looptender's own files cannot be found: %v; nothing changed", err)
		return exitFailed
	}
	cfgPath := filepath.Join(dir, config.FileName)
	if _, err := os.Lstat(dir); err == nil {
		return startGoalAgain(e, o, goal, info.Size(), project, name, cfgPath, input)
	}
	if !startFirstSessionByPerson() {
		e.errf("%s", startGoalNotPerson)
		return exitFailed
	}
	p, ok := startGoalPrompter(e, input)
	if !ok {
		e.errf("%s", startGoalNoTerminal)
		return exitFailed
	}
	agent, err := startGoalAgent(e, o.agent, p, lookPath)
	if err != nil {
		e.errf("start --goal: %v; nothing changed", err)
		return exitUsage
	}
	permissions := initPermissionsEdit
	if o.readOnly {
		permissions = initPermissionsNone
	}
	args := []string{"--non-interactive", "--json", "--name", name, "--project", project, "--agent", agent, "--goal-file", goal, "--agent-permissions", permissions}
	review := func(plan initOptions, cfg *config.Config, files map[string][]byte) error {
		r := startGoalReview{name: name, goal: goal, goalBytes: info.Size(), project: plan.project, cfg: cfg, notices: initHeadlessNotices(plan, cfg.Loop.Agent), foreground: o.foreground,
			message:  prompt.CurrentWakeText(string(files["prompt.md"]), prompt.WakeFacts{NoChildren: true}),
			appended: "After this text looptender adds its wake header and the goal record: the title " + name + ", and " + goal + " as the objective and acceptance reference.",
			progress: progressFilePath(filepath.Join(plan.directory, config.FileName))}
		if plan.permissions != nil {
			var b bytes.Buffer
			plan.permissions.list(&b)
			r.permissions = strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
		}
		return confirmStartGoal(e, p, r)
	}
	var out bytes.Buffer
	if code := setupLoopReviewed(env{e.ctx, &out, e.stderr}, args, strings.NewReader(""), lookPath, nil, review); code != exitOK {
		return code
	}
	var created initReport
	if json.Unmarshal(out.Bytes(), &created) != nil || created.ConfigPath == "" {
		e.errf("start --goal: setup did not report the loop it wrote; nothing was started. Inspect %s, then run the same command again", dir)
		return exitFailed
	}
	cfgPath = created.ConfigPath
	progress, err := createProgressFile(cfgPath, progressFacts{Loop: name, Project: created.Project, GoalFile: goal, ConfigPath: cfgPath, Control: "disabled", State: "not observed", Did: "no check has run yet", Now: time.Now()})
	if err != nil {
		e.errf("start --goal: warning: the progress file could not be created (%v); the loop starts without it", err)
		progress = ""
	}
	return startGoalLoop(e, o, name, cfgPath, progress)
}

func startGoalLoop(e env, o startGoalOptions, name, cfgPath, progress string) int {
	fmt.Fprintf(e.stdout, "Loop %s is set up. Starting it.\n", name)
	if progress != "" {
		fmt.Fprintf(e.stdout, "Progress is written to this file, which any editor can show:\n  %s\n", progress)
	}
	if o.foreground {
		return startResolved(plainChecks(e), cfgPath, false, false, nil)
	}
	code := startResolved(e, cfgPath, true, false, nil)
	if code != exitOK {
		e.errf("start --goal: the loop is set up but was not started. After fixing what is reported above, run the same command again")
		return code
	}
	if ctl, err := loadStartGoalControl(cfgPath); err == nil {
		switch ctl {
		case "completed":
			fmt.Fprintf(e.stdout, "The loop is marked complete, so the agent is not woken. To give it more work, change the goal file, then run:\n  looptender resume -c %s\n", shellQuote(cfgPath))
		case "awaiting user", "paused", "stop requested":
			fmt.Fprintf(e.stdout, "The loop is held (%s), so the agent is not woken. When you are ready, run:\n  looptender resume -c %s\n", ctl, shellQuote(cfgPath))
		}
	}
	fmt.Fprintln(e.stdout, "You can close the editor and this terminal. The supervisor does not restart after this computer restarts: run the same command again then.")
	return exitOK
}

func loadStartGoalControl(cfgPath string) (string, error) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return "", err
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil {
		return "", err
	}
	return ctl.Summary(), nil
}

func startGoalAgain(e env, o startGoalOptions, goal string, goalBytes int64, project, name, cfgPath string, input io.Reader) int {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		e.errf("start --goal: a loop named %s is already set up in %s, but its configuration cannot be read. Run looptender doctor -c %s, or choose another name with --name; nothing changed", name, filepath.Dir(cfgPath), shellQuote(cfgPath))
		return exitFailed
	}
	if progressGoalFile(cfg.Loop.StateDir, cfg.Loop.Name) != goal {
		e.errf("start --goal: another loop is already named %s, and it is not for this goal file. Choose a name with --name; nothing changed", name)
		return exitFailed
	}
	repos := cfg.Loop.Progress.Repositories
	if o.agent != "" || o.readOnly || (o.project != "" && (len(repos) == 0 || repos[0] != project)) {
		e.errf("start --goal: loop %s is already set up for this goal file, so --agent, --read-only and another --project no longer apply; its configuration is %s. Run the command without them; nothing changed", name, cfgPath)
		return exitUsage
	}
	progress := progressFilePath(cfgPath)
	if info, err := os.Lstat(progress); err != nil || !info.Mode().IsRegular() {
		progress = ""
	}
	first, ferr := startOpensFirstSession(cfg)
	if first || ferr != nil {
		if !startFirstSessionByPerson() {
			e.errf("%s", startGoalNotPerson)
			return exitFailed
		}
		p, ok := startGoalPrompter(e, input)
		if !ok {
			e.errf("%s", startGoalNoTerminal)
			return exitFailed
		}
		m, err := prompt.ComposeWakeWith(cfg.Loop, prompt.WakeFacts{NoChildren: true})
		if err != nil {
			e.errf("start --goal: the first message of loop %s cannot be composed (%v); nothing changed", name, err)
			return exitFailed
		}
		r := startGoalReview{name: name, goal: goal, goalBytes: goalBytes, cfg: cfg, permissions: savedPermissionLines(cfg.Loop.Agent), message: m.Text, appended: "looptender adds its wake header before this text.", progress: progress, foreground: o.foreground}
		if len(repos) > 0 {
			r.project = repos[0]
		}
		fmt.Fprintf(e.stdout, "Loop %s was set up for this goal file earlier, and its agent has not started yet.\n", name)
		if err := confirmStartGoal(e, p, r); err != nil {
			if !errors.Is(err, errInitReviewDeclined) {
				e.errf("start --goal: %v; nothing changed", err)
			}
			return exitFailed
		}
	} else {
		fmt.Fprintf(e.stdout, "Loop %s is already set up for this goal file, and its agent has a session, so there is nothing to review.\n", name)
	}
	return startGoalLoop(e, o, name, cfgPath, progress)
}

func savedPermissionLines(a config.Agent) []string {
	switch {
	case a.Claude != nil:
		var out []string
		if a.Claude.PermissionMode != "" {
			out = append(out, "  permission_mode: "+a.Claude.PermissionMode)
		}
		if len(a.Claude.ExtraArgs) > 0 {
			out = append(out, "  arguments given to Claude Code: "+strings.Join(a.Claude.ExtraArgs, " "))
		}
		return out
	case a.Codex != nil:
		var out []string
		if a.Codex.Sandbox != "" {
			out = append(out, "  sandbox: "+a.Codex.Sandbox)
		}
		if len(a.Codex.ExtraArgs) > 0 {
			out = append(out, "  arguments given to Codex: "+strings.Join(a.Codex.ExtraArgs, " "))
		}
		return out
	}
	return nil
}

func startGoalFile(path string) (string, os.FileInfo, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", nil, fmt.Errorf("the path %s cannot be resolved", path)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	info, err := os.Stat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%s is not a file that can be read. Save the goal as plain text first, then name that file", path)
	}
	return abs, info, nil
}

func startGoalProject(ctx context.Context, given, goal string) (string, error) {
	problem := initProjectProblem(ctx)
	if given != "" {
		if err := problem(given); err != nil {
			return "", err
		}
		return existingDirectory(given)
	}
	var candidates []string
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, cwd)
	}
	candidates = append(candidates, filepath.Dir(goal))
	for _, dir := range candidates {
		if problem(dir) == nil {
			return existingDirectory(dir)
		}
	}
	return "", fmt.Errorf("neither this folder nor the goal file's folder is a Git project with a commit, and the agent works in one. Run the command in the project's folder, name it with --project, or %s", initGitRemedyText)
}

func startGoalName(project, goal string) string {
	stem := strings.TrimSuffix(filepath.Base(goal), filepath.Ext(goal))
	name := initCorrectedName(filepath.Base(project) + "-" + stem)
	if name == "" {
		return "goal"
	}
	return name
}

func startGoalPrompter(e env, input io.Reader) (initPrompter, bool) {
	p := initPrompter{e: e, r: bufio.NewReader(input), terminal: initInputIsTerminal(input)}
	if !p.terminal {
		return p, false
	}
	if f, ok := input.(*os.File); ok {
		p.tty = f
	}
	return p, p.canSeeTypedAhead()
}

var startGoalAgents = []string{"claude", "codex"}

func startGoalAgent(e env, given string, p initPrompter, lookPath func(string) (string, error)) (string, error) {
	var installed []string
	for _, a := range startGoalAgents {
		if _, err := lookPath(a); err == nil {
			installed = append(installed, a)
		}
	}
	if given != "" {
		for _, a := range installed {
			if a == given {
				return a, nil
			}
		}
		for _, a := range startGoalAgents {
			if a == given {
				return "", fmt.Errorf("--agent %s: the %s program is not on PATH", given, given)
			}
		}
		return "", errors.New("--agent is claude or codex: start --goal starts a headless Claude Code or Codex session. For any other agent, set the loop up with looptender init")
	}
	switch len(installed) {
	case 0:
		return "", errors.New("neither claude (Claude Code) nor codex (Codex) is on PATH, and start --goal starts one of them. Install and sign in to one first")
	case 1:
		return installed[0], nil
	}
	if a := startGoalListedAgent(installed); a != "" {
		return a, nil
	}
	return p.agent(installed)
}

func startGoalListedAgent(installed []string) string {
	path, err := config.StandardRoutesPath()
	if err != nil {
		return ""
	}
	routes, err := config.LoadRoutes(path)
	if err != nil {
		return ""
	}
	for _, r := range routes.Routes {
		if r.Disabled {
			continue
		}
		agent := map[string]string{"claude-code": "claude", "codex": "codex"}[r.Provider]
		for _, a := range installed {
			if a == agent {
				return a
			}
		}
		return ""
	}
	return ""
}

func startGoalRoute(cfg *config.Config) string {
	a := cfg.Loop.Agent
	label := initAgentLabel(a.Adapter)
	login := "its current login"
	if a.Account != "" {
		login = "the account " + a.Account
	}
	model := "the model its program is configured with"
	if m := a.Model(); m != "" {
		model = "the model " + m
	}
	other := "No other route: at a usage limit the loop waits for the reset."
	if cfg.FallbackSet != nil && len(cfg.FallbackSet.Candidates) > 0 {
		other = fmt.Sprintf("%d other route(s) can take over at a usage limit: %s.", len(cfg.FallbackSet.Candidates), idList(candidateIDs(cfg.FallbackSet)))
	}
	return fmt.Sprintf("%s, on %s and %s. %s", label, login, model, other)
}

func startGoalLimits(cfg *config.Config) string {
	l := cfg.Loop
	text := fmt.Sprintf("a check every %s; a nudge after %s without a change in Git, at most %d, at least %s apart; at most %d re-prompts after an error, %s apart",
		l.Daemon.Interval.Duration, l.Progress.StallAfter.Duration, l.Progress.MaxNudges, l.Progress.MinWakeInterval.Duration, l.Errors.MaxReprompts, l.Errors.Backoff.Duration)
	if l.Limits.MaxSends > 0 {
		text += fmt.Sprintf("; at most %d messages in all", l.Limits.MaxSends)
	} else {
		text += "; no limit on messages in all"
	}
	if l.Limits.Deadline != "" {
		text += "; stops at " + l.Limits.Deadline
	} else {
		text += "; no deadline"
	}
	return text + ". After the nudges or re-prompts are used up the loop holds for you. An outcome looptender cannot tell holds it too, and is never retried."
}

func printStartGoalReview(w io.Writer, r startGoalReview) {
	fmt.Fprintf(w, "\nReview: start loop %s from a goal file\n\n", r.name)
	fmt.Fprintf(w, "Goal file\n  %s (%d bytes)\n  The agent is told to read it at the start of every turn, so a saved change reaches its next turn. looptender never writes to it.\n", r.goal, r.goalBytes)
	fmt.Fprintf(w, "Project\n  %s\n", r.project)
	fmt.Fprintf(w, "Route\n  %s\n", startGoalRoute(r.cfg))
	fmt.Fprintln(w, "Permissions")
	if len(r.permissions) == 0 {
		fmt.Fprintln(w, "  None added. The agent keeps its own settings, so it may be unable to change files or to mark the goal complete.")
	}
	for _, line := range r.permissions {
		fmt.Fprintln(w, line)
	}
	for _, n := range r.notices {
		fmt.Fprintf(w, "  Note: %s\n", n)
	}
	fmt.Fprintln(w, "Folders the agent may write, where its settings allow writing")
	folders := newServiceFolders()
	folders.addRoute(r.cfg.Loop.Agent)
	for _, f := range folders.folders {
		fmt.Fprintf(w, "  %s (%s)\n", f.path, f.role)
	}
	fmt.Fprintf(w, "First message\n  looptender's standing instructions, then its words about the goal file. Type show to read all of it before you answer.\n  %s\n", r.appended)
	fmt.Fprintf(w, "Limits\n  %s\n", startGoalLimits(r.cfg))
	if r.foreground {
		fmt.Fprintln(w, "Supervisor\n  Runs in this terminal until you press Ctrl-C.")
	} else {
		fmt.Fprintln(w, "Supervisor\n  Runs in the background after this command ends. It does not restart after this computer restarts.")
	}
	if r.progress != "" {
		fmt.Fprintf(w, "Progress\n  %s\n  looptender writes it from its own records. It is in looptender's own folder, not in the project.\n", r.progress)
	}
	fmt.Fprintln(w)
}

func confirmStartGoal(e env, p initPrompter, r startGoalReview) error {
	printStartGoalReview(e.stdout, r)
	for {
		if !p.flush() || !p.canSeeTypedAhead() {
			return errors.New("this terminal cannot discard input typed ahead, so the review cannot be confirmed safely")
		}
		if err := e.ctx.Err(); err != nil {
			return err
		}
		fmt.Fprint(e.stdout, "Type yes to start the agent, or show to read the first message. Anything else cancels: ")
		line, err := readInitLine(e.ctx, p.r)
		if err != nil && line == "" {
			fmt.Fprintln(e.stdout, "\nCancelled: no answer was read. Nothing was written and nothing started.")
			return errInitReviewDeclined
		}
		switch strings.TrimSpace(line) {
		case "yes":
			return nil
		case "show":
			fmt.Fprintf(e.stdout, "\n----- first message -----\n%s\n----- end -----\n%s\n\n", strings.TrimRight(r.message, "\n"), r.appended)
		default:
			fmt.Fprintln(e.stdout, "Cancelled: the answer was not yes. Nothing was written and nothing started.")
			return errInitReviewDeclined
		}
	}
}
