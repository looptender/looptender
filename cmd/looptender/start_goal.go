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
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/goaltext"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/userdir"
)

type startGoalOptions struct {
	goal, agent, project, name string
	readOnly, foreground       bool
	progressBeside             bool
}

const startGoalNotPerson = "start --goal stopped, nothing changed. Starting an agent's first session is a person's step, taken after reading a review. Run this command yourself in a terminal window, not from inside BB or from a session looptender supervises."

const startGoalNoTerminal = "start --goal stopped, nothing changed. You answer its review by typing yes after reading it, so it must run in a terminal window with nothing piped or typed in before the question. macOS and Linux terminals work. On Windows, set the loop up with looptender init --non-interactive --goal-file FILE and start it with looptender start -c"

const startGoalOutputHidden = "start --goal stopped, nothing changed. Its review must appear on your screen before you answer, and this command's output is going to a file or another program. Run it again without > or |."

const startGoalIDPlaceholder = "made when you answer yes"

const startGoalBesideTaken = "A file with this name already exists, so it will not be written. Progress is written only to the file above."

func goalFileIsLink(path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	info, err := os.Lstat(abs)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

var startGoalOutputIsTerminal = func(w io.Writer) bool { return outputIsTerminal(w) }

type startGoalReview struct {
	name, goal, project string
	goalBytes           int64
	cfg                 *config.Config
	permissions         []string
	notices             []string
	message             string
	messageNote         string
	wholeMessage        bool
	progress            string
	progressBeside      string
	progressBesideNote  string
	foreground          bool
}

type startGoalErrors struct {
	w       io.Writer
	cfgPath string
}

func (s *startGoalErrors) Write(b []byte) (int, error) {
	for _, line := range strings.SplitAfter(string(b), "\n") {
		if out := startGoalPlainLine(line, s.cfgPath); out != "" {
			_, _ = io.WriteString(s.w, out)
		}
	}
	return len(b), nil
}

func startGoalPlainLine(line, cfgPath string) string {
	switch {
	case line == "" || strings.HasPrefix(line, "warning: This loop has a single route"):
		return ""
	case strings.HasPrefix(line, "start: configuration or fallbacks cannot be read"):
		return "start --goal: the loop's saved settings cannot be read, so nothing was started. To see what is wrong, run: looptender doctor -c " + shellQuote(cfgPath) + "\n"
	case strings.HasPrefix(line, "start: another daemon is running"):
		return "start --goal: this loop's supervisor is already running, so nothing more was started. To see what it is doing, run: looptender status -c " + shellQuote(cfgPath) + "\n"
	case strings.HasPrefix(line, "init: "):
		return "start --goal: " + strings.TrimPrefix(line, "init: ")
	}
	return line
}

func startGoalReviewer(e env, input io.Reader) (initPrompter, bool) {
	if !startFirstSessionByPerson() {
		e.errf("%s", startGoalNotPerson)
		return initPrompter{}, false
	}
	if !startGoalOutputIsTerminal(e.stdout) {
		e.errf("%s", startGoalOutputHidden)
		return initPrompter{}, false
	}
	p, ok := startGoalPrompter(e, input)
	if !ok {
		e.errf("%s", startGoalNoTerminal)
	}
	return p, ok
}

func startFromGoal(e env, o startGoalOptions, input io.Reader, lookPath func(string) (string, error)) int {
	goal, goalBytes, err := startGoalFile(o.goal)
	if err != nil {
		e.errf("start --goal: %v. Nothing changed", err)
		return exitUsage
	}
	if o.progressBeside && !progressBesideSupported {
		e.errf("start --goal: --progress-beside is for macOS and Linux. Nothing changed")
		return exitUsage
	}
	if o.progressBeside && goalFileIsLink(o.goal) {
		e.errf("start --goal: %s is a link to another file, and --progress-beside follows no link. Name the file itself, or leave out --progress-beside. Nothing changed", o.goal)
		return exitUsage
	}
	besideTaken := false
	project, err := startGoalProject(e.ctx, o.project, goal)
	if err != nil {
		e.errf("start --goal: %v. Nothing changed", err)
		return exitUsage
	}
	name := o.name
	if name == "" {
		name = startGoalName(project, goal)
	} else if err := initNameProblem(name); err != nil {
		e.errf("start --goal: --name: %v. Nothing changed", err)
		return exitUsage
	}
	dir, err := userdir.Config("loops", name)
	if err != nil {
		e.errf("start --goal: the folder for looptender's own files cannot be found: %v. Nothing changed", err)
		return exitFailed
	}
	cfgPath := filepath.Join(dir, config.FileName)
	if _, err := os.Lstat(dir); err == nil {
		return startGoalAgain(e, o, goal, goalBytes, project, name, cfgPath, input)
	}
	p, ok := startGoalReviewer(e, input)
	if !ok {
		return exitFailed
	}
	agent, err := startGoalAgent(e, o.agent, p, lookPath)
	if err != nil {
		e.errf("start --goal: %v. Nothing changed", err)
		return exitUsage
	}
	permissions := initPermissionsEdit
	if o.readOnly {
		permissions = initPermissionsNone
	}
	args := []string{"--non-interactive", "--json", "--name", name, "--project", project, "--agent", agent, "--goal-file", goal, "--agent-permissions", permissions}
	shown := ""
	review := func(plan initOptions, cfg *config.Config, files map[string][]byte) error {
		spec := setupGoalSpec(plan)
		if spec == nil {
			return errors.New("setup planned no goal record")
		}
		if first, err := startOpensFirstSession(cfg); first || err != nil {
			if why := terminalCoordinatorLaunchRefusal(); why != "" {
				return fmt.Errorf("%s. Nothing was written and nothing started", why)
			}
		}
		preview, err := startGoalPreview(e, plan, cfg, string(files["prompt.md"]), *spec, "")
		if err != nil {
			return err
		}
		shown = preview
		r := startGoalReview{name: name, goal: goal, goalBytes: goalBytes, project: plan.project, cfg: cfg, notices: initHeadlessNotices(plan, cfg.Loop.Agent), foreground: o.foreground, message: preview,
			messageNote: "Where it says \"" + startGoalIDPlaceholder + "\", the goal record's id goes; that id is made when you answer yes. Nothing else differs.",
			progress:    progressFilePath(filepath.Join(plan.directory, config.FileName))}
		if o.progressBeside {
			r.progressBeside = progressBesidePath(goal)
			if besideTaken = progressBesideTaken(r.progressBeside); besideTaken {
				r.progressBesideNote = startGoalBesideTaken
			}
		}
		if plan.permissions != nil {
			var b bytes.Buffer
			plan.permissions.list(&b)
			r.permissions = strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
		}
		return confirmStartGoal(e, p, r)
	}
	var out bytes.Buffer
	if code := setupLoopReviewed(env{e.ctx, &out, &startGoalErrors{e.stderr, cfgPath}}, args, strings.NewReader(""), lookPath, nil, review); code != exitOK {
		return code
	}
	var created initReport
	if json.Unmarshal(out.Bytes(), &created) != nil || created.ConfigPath == "" {
		e.errf("start --goal: setup did not report the loop it wrote; nothing was started. Inspect %s, then run the same command again", dir)
		return exitFailed
	}
	cfgPath = created.ConfigPath
	cfg, err := config.Load(cfgPath)
	if err != nil {
		e.errf("start --goal: loop %s is set up, but its saved settings cannot be read, so the agent was not started. To see what is wrong, run: looptender doctor -c %s", name, shellQuote(cfgPath))
		return exitFailed
	}
	progress, progressErr := createProgressFile(cfg, goal, time.Now())
	saved, err := prompt.ComposeWakeWith(cfg.Loop, prompt.WakeFacts{NoChildren: true})
	if err != nil || saved.Text != startGoalWithID(shown, saved.GoalID) {
		markFirstMessageDiffered(cfg, true)
		e.errf("start --goal: loop %s is set up, but the first message it saved is not word for word the one the review showed, so the agent was not started. Run the same command again: it shows the saved message in a new review, and starts the agent on your yes", name)
		return exitFailed
	}
	if progressErr != nil {
		e.errf("start --goal: no progress file is written for this loop: %v. The loop starts without it; looptender status -c %s shows how it is doing", progressErr, shellQuote(cfgPath))
	} else if o.progressBeside && !besideTaken {
		if beside, err := startProgressBeside(cfg, time.Now()); err != nil {
			e.errf("start --goal: no progress file is written beside the goal file (%s: %v). Progress is still written to looptender's own folder", beside, err)
		} else {
			progress = beside
		}
	}
	return startGoalLoop(e, o, name, project, cfg, progress)
}

func startGoalPreview(e env, plan initOptions, cfg *config.Config, rawPrompt string, spec control.GoalSpec, goalText string) (string, error) {
	if plan.decisions != nil || plan.feedbackRecords != nil || plan.reviewCarry != nil || (plan.agreement != nil && plan.agreement.State == initAgreementPlanned) {
		return "", errors.New("setup plans a record that this review cannot show in the first message")
	}
	scratch, err := os.MkdirTemp("", "looptender-review-")
	if err != nil {
		return "", fmt.Errorf("the first message cannot be put together: %v", err)
	}
	defer os.RemoveAll(scratch)
	var problems bytes.Buffer
	initRecordMemoryDir(env{e.ctx, io.Discard, &problems}, plan, scratch, io.Discard)
	if problems.Len() > 0 {
		return "", errors.New("the project's memory folder cannot be named for this loop, so the first message cannot be shown as it would be sent")
	}
	loop := cfg.Loop
	loop.StateDir = scratch
	if goalText != "" {
		if _, err := goaltext.Capture(scratch, goalText, 1, time.Now()); err != nil {
			return "", fmt.Errorf("the goal's text cannot be put into the first message: %v", err)
		}
		loop.GoalTextFile = goaltext.Path(scratch)
	}
	m, err := prompt.ComposeGoalPreview(loop, prompt.CurrentWakeText(rawPrompt, prompt.WakeFacts{NoChildren: true}), startGoalIDPlaceholder, spec)
	if err != nil {
		return "", err
	}
	return m.Text, nil
}

func startGoalWithID(shown, id string) string {
	return strings.Replace(shown, "\"id\": \""+startGoalIDPlaceholder+"\"", "\"id\": \""+id+"\"", 1)
}

func startGoalLoop(e env, o startGoalOptions, name, project string, cfg *config.Config, progress string) int {
	cfgPath := cfg.Path()
	if daemonLockHeld(cfg.Loop.StateDir) {
		fmt.Fprintf(e.stdout, "Loop %s is already running, so there is nothing to start.\n", name)
		startGoalSaysProgress(e, progress, cfgPath)
		return exitOK
	}
	var slot *coordinatorLaunchSlot
	if first, err := startOpensFirstSession(cfg); first || err != nil {
		var why string
		if slot, why = terminalCoordinatorLaunch(); why != "" {
			e.errf("start --goal: loop %s is set up but was not started: %s. Run the same command again later", name, why)
			return exitFailed
		}
		if err := slot.begin(terminalCoordinatorLaunchEntry(name, project, state.Primary, cfg.Loop.Agent.Account, "")); err != nil {
			slot.Release()
			e.errf("start --goal: loop %s is set up but was not started: the launch could not be recorded (%v). Run the same command again later", name, err)
			return exitFailed
		}
	}
	remakeProgressFile(cfg, time.Now())
	fmt.Fprintf(e.stdout, "Loop %s is set up. Starting it.\n", name)
	startGoalSaysProgress(e, progress, cfgPath)
	plain := e
	plain.ctx = withLaunchCounted(plain.ctx)
	plain.stderr = &startGoalErrors{e.stderr, cfgPath}
	if o.foreground {
		plain.ctx = withStartAcknowledged(plain.ctx, func() { _ = slot.end(coordinatorLaunchDone, "") })
		code := startResolved(plainChecks(plain), cfgPath, false, false, nil)
		if slot.pending() {
			e.errf("start --goal: %s. To go on after checking it, run the same command again, then looptender resume -c %s", unclearTerminalStartText(name, cfgPath, holdUnclearTerminalStart(slot, cfg.Loop.StateDir)), shellQuote(cfgPath))
		}
		return code
	}
	refused := false
	plain.ctx = withStartNothingRan(plain.ctx, &refused)
	code := startResolved(plain, cfgPath, true, false, nil)
	if code != exitOK && slot.pending() && refused {
		_ = slot.end(coordinatorLaunchFailed, plainStartRefused)
		e.errf("start --goal: loop %s is set up, but no supervisor was started and the loop is not held. This attempt is counted as one of the day's coordinator launches. After fixing what is reported above, run the same command again", name)
		return code
	}
	if code != exitOK && slot.pending() {
		e.errf("start --goal: %s. To go on after checking it, run the same command again, then looptender resume -c %s", unclearTerminalStartText(name, cfgPath, holdUnclearTerminalStart(slot, cfg.Loop.StateDir)), shellQuote(cfgPath))
		return code
	}
	_ = slot.end(coordinatorLaunchDone, "")
	if code != exitOK {
		e.errf("start --goal: the loop is set up but was not started. After fixing what is reported above, run the same command again")
		return code
	}
	if ctl, err := control.Load(cfg.Loop.StateDir); err == nil {
		switch summary := ctl.Summary(); summary {
		case "completed":
			fmt.Fprintf(e.stdout, "The loop is marked complete, so the agent is not woken. To give it more work, change the goal file, then run:\n  looptender resume -c %s\n", shellQuote(cfgPath))
		case "awaiting user", "paused", "stop requested":
			fmt.Fprintf(e.stdout, "The loop is held (%s), so the agent is not woken. When you are ready, run:\n  looptender resume -c %s\n", summary, shellQuote(cfgPath))
		}
	}
	fmt.Fprintln(e.stdout, "You can close the editor and this terminal. The supervisor does not restart after this computer restarts: run the same command again then.")
	return exitOK
}

func startGoalSaysProgress(e env, progress, cfgPath string) {
	if progress != "" {
		fmt.Fprintf(e.stdout, "Progress is written to this file, which any editor can show. It says DONE at the top when the agent marks the goal complete:\n  %s\n", progress)
		return
	}
	fmt.Fprintf(e.stdout, "To see how it is doing, run:\n  looptender status -c %s\n", shellQuote(cfgPath))
}

func loopGoalFile(stateDir, loop string) string {
	g, err := control.LoadGoal(stateDir)
	if err != nil || g == nil || g.OwningLoop != loop || len(g.Revisions) == 0 {
		return ""
	}
	refs := g.Revisions[len(g.Revisions)-1].Spec.ObjectiveRefs
	if len(refs) != 1 {
		return ""
	}
	return refs[0]
}

func startGoalConfiguredAgent(a config.Agent) string {
	switch {
	case a.Claude != nil:
		return "claude"
	case a.Codex != nil:
		return "codex"
	}
	return a.Adapter
}

func startGoalAgain(e env, o startGoalOptions, goal string, goalBytes int64, project, name, cfgPath string, input io.Reader) int {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		e.errf("start --goal: a loop named %s is already set up in %s, but its saved settings cannot be read. To see what is wrong, run looptender doctor -c %s, or choose another name with --name. Nothing changed", name, filepath.Dir(cfgPath), shellQuote(cfgPath))
		return exitFailed
	}
	if loopGoalFile(cfg.Loop.StateDir, cfg.Loop.Name) != goal {
		e.errf("start --goal: another loop is already named %s, and it is not for this goal file. Add --name with a name of your own. Nothing changed", name)
		return exitFailed
	}
	repos := cfg.Loop.Progress.Repositories
	saved := savedPermissionLines(cfg.Loop.Agent)
	switch configured := startGoalConfiguredAgent(cfg.Loop.Agent); {
	case o.agent != "" && o.agent != configured:
		e.errf("start --goal: loop %s is already set up for this goal file with %s, not %s. Leave out --agent to go on with it, or add --name with a new name to set up a second loop. Nothing changed", name, configured, o.agent)
		return exitUsage
	case o.readOnly && len(saved) > 0:
		e.errf("start --goal: loop %s was set up with permissions for its agent, and --read-only cannot take them away now. Leave out --read-only to go on with it, or add --name with a new name to set up a second loop. Nothing changed", name)
		return exitUsage
	case o.progressBeside:
		e.errf("start --goal: loop %s is already set up for this goal file, and --progress-beside is chosen only when a loop is first set up. Leave out --progress-beside to go on with it, or add --name with a new name to set up a second loop. Nothing changed", name)
		return exitUsage
	case o.project != "" && (len(repos) == 0 || repos[0] != project):
		e.errf("start --goal: loop %s is already set up for another project. Leave out --project to go on with it, or add --name with a new name to set up a second loop. Nothing changed", name)
		return exitUsage
	}
	progress, rec := progressFileOf(cfg)
	if daemonLockHeld(cfg.Loop.StateDir) {
		return startGoalLoop(e, o, name, project, cfg, progress)
	}
	first, ferr := startOpensFirstSession(cfg)
	if !first && ferr == nil {
		fmt.Fprintf(e.stdout, "Loop %s is already set up for this goal file, and its agent has a session, so there is nothing to review.\n", name)
		return startGoalLoop(e, o, name, project, cfg, progress)
	}
	p, ok := startGoalReviewer(e, input)
	if !ok {
		return exitFailed
	}
	m, err := prompt.ComposeWakeWith(cfg.Loop, prompt.WakeFacts{NoChildren: true})
	if err != nil {
		e.errf("start --goal: the first message of loop %s cannot be put together (%v). Nothing changed", name, err)
		return exitFailed
	}
	r := startGoalReview{name: name, goal: goal, goalBytes: goalBytes, cfg: cfg, permissions: saved, notices: savedGoalNotices(cfg, goal), message: m.Text, wholeMessage: true, progress: progress, foreground: o.foreground}
	if len(repos) > 0 {
		r.project = repos[0]
	}
	if progress != "" && progressBesideOurs(rec) {
		r.progressBeside = rec.Beside.Path
		if words, ok := progressBesideWords[rec.Beside.Problem]; ok {
			r.progressBesideNote = "It is not written: " + words + "."
		}
	}
	switch {
	case rec != nil && rec.GoalFile == goal && rec.MessageDiffered:
		fmt.Fprintf(e.stdout, "Loop %s was set up for this goal file earlier, but the first message it saved was not word for word the one that review showed, so its agent was not started. This review shows everything that is saved now; read all of it.\n", name)
	case rec != nil && rec.GoalFile == goal:
		fmt.Fprintf(e.stdout, "Loop %s was set up for this goal file earlier, and its agent has not started yet. This review shows what is saved now.\n", name)
	default:
		fmt.Fprintf(e.stdout, "Loop %s exists and refers to this goal file, but looptender has no record that start --goal set it up: another command may have, with other choices. This review shows everything that is saved now; read all of it.\n", name)
	}
	if err := confirmStartGoal(e, p, r); err != nil {
		if !errors.Is(err, errInitReviewDeclined) {
			e.errf("start --goal: %v. Nothing changed", err)
		}
		return exitFailed
	}
	markFirstMessageDiffered(cfg, false)
	return startGoalLoop(e, o, name, project, cfg, progress)
}

func envNames(env map[string]string) string {
	names := make([]string, 0, len(env))
	for k := range env {
		names = append(names, k)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func savedPermissionLines(a config.Agent) []string {
	var out []string
	switch {
	case a.Claude != nil:
		if a.Claude.PermissionMode != "" {
			out = append(out, "  permission_mode: "+a.Claude.PermissionMode)
		}
		if len(a.Claude.ExtraArgs) > 0 {
			out = append(out, "  arguments given to Claude Code: "+strings.Join(a.Claude.ExtraArgs, " "))
		}
	case a.Codex != nil:
		if a.Codex.Sandbox != "" {
			out = append(out, "  sandbox: "+a.Codex.Sandbox)
		}
		if len(a.Codex.WritableRoots) > 0 {
			out = append(out, "  more folders Codex may write: "+strings.Join(a.Codex.WritableRoots, ", "))
		}
		if a.Codex.NetworkAccess {
			out = append(out, "  network access: on")
		}
		if len(a.Codex.ExtraArgs) > 0 {
			out = append(out, "  arguments given to Codex: "+strings.Join(a.Codex.ExtraArgs, " "))
		}
	}
	return out
}

func savedRouteLines(a config.Agent) []string {
	cli, env := "", map[string]string(nil)
	switch {
	case a.Claude != nil:
		cli, env = a.Claude.CLI, a.Claude.Env
	case a.Codex != nil:
		cli, env = a.Codex.CLI, a.Codex.Env
	}
	var out []string
	if cli != "" {
		out = append(out, "Program: "+cli)
	}
	if len(env) > 0 {
		out = append(out, "Environment variables set for it (names only): "+envNames(env))
	}
	return out
}

func savedGoalNotices(cfg *config.Config, goal string) []string {
	a := cfg.Loop.Agent
	repos := cfg.Loop.Progress.Repositories
	if a.Claude == nil || len(repos) == 0 || pathWithin(repos[0], goal) {
		return nil
	}
	for _, arg := range a.Claude.ExtraArgs {
		if strings.Contains(arg, claudeReadRule(goal)) {
			return nil
		}
	}
	return []string{"The goal file is outside the project, and the saved settings hold no rule that lets Claude Code read it there, so the agent may be unable to read its goal. Move the goal file into the project."}
}

var (
	errGoalNotUTF8 = errors.New("the goal file is not saved as UTF-8 text, which is what the agent reads. Save it again as UTF-8: in Notepad, choose Save As and the encoding UTF-8; in TextEdit, choose Format > Make Plain Text, then save")
	errGoalEmpty   = errors.New("the goal file is empty. Write the goal, save the file, then run the command again")
	errGoalLarge   = errors.New("the goal file is larger than 1 MiB. Keep the goal to what the agent must read, and put long material in the project")
)

func startGoalFile(path string) (string, int64, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", 0, fmt.Errorf("the path %s cannot be resolved", path)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	unreadable := fmt.Errorf("%s is not a file that can be read. Save the goal as plain text first, then name that file", path)
	info, err := os.Stat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return "", 0, unreadable
	}
	b, err := readSetupTask(abs)
	switch {
	case errors.Is(err, errTaskNotUTF8):
		return "", 0, errGoalNotUTF8
	case errors.Is(err, errTaskEmpty):
		return "", 0, errGoalEmpty
	case errors.Is(err, errTaskTooLarge):
		return "", 0, errGoalLarge
	case errors.Is(err, errTaskUnsupported):
		return "", 0, errors.New("goal files cannot be read on this kind of computer yet")
	case err != nil:
		return "", 0, unreadable
	}
	return abs, int64(len(b)), nil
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
	return "", errors.New("the agent works in a Git project, and neither the folder you are in nor the goal file's folder is one. Do one of these, then run the command again: change to your project's folder with cd; or add --project and the project's folder; or, to make the folder you are in a new project, run git init and then git commit --allow-empty -m \"Initial commit\"")
}

func startGoalName(project, goal string) string {
	stem := strings.TrimSuffix(filepath.Base(goal), filepath.Ext(goal))
	name := initCorrectedName(filepath.Base(project) + "-" + stem)
	if !initNameValid(name) {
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
	other := "There is no other route: at a usage limit the loop waits and sends nothing until the limit resets, which can be days for a weekly limit."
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
	fmt.Fprintln(w, "PERMISSIONS THE AGENT GETS (read this first; one yes below grants all of it)")
	if len(r.permissions) == 0 {
		fmt.Fprintln(w, "  None added. The agent keeps its own settings, so it may be unable to change files or to mark the goal complete.")
	}
	for _, line := range r.permissions {
		fmt.Fprintln(w, line)
	}
	fmt.Fprintln(w, "  Folders the agent may write, where its settings allow writing:")
	folders := newServiceFolders()
	folders.addRoute(r.cfg.Loop.Agent)
	for _, f := range folders.folders {
		fmt.Fprintf(w, "    %s (%s)\n", f.path, f.role)
	}
	for _, n := range r.notices {
		fmt.Fprintf(w, "  Note: %s\n", n)
	}
	fmt.Fprintf(w, "Goal file\n  %s (%d bytes)\n  The agent is told to read it at the start of every turn, so a saved change reaches its next turn. looptender never writes to it.\n", r.goal, r.goalBytes)
	fmt.Fprintf(w, "Project\n  %s\n", r.project)
	fmt.Fprintf(w, "Route\n  %s\n", startGoalRoute(r.cfg))
	for _, line := range savedRouteLines(r.cfg.Loop.Agent) {
		fmt.Fprintf(w, "  %s\n", line)
	}
	if r.wholeMessage {
		fmt.Fprintf(w, "First message, exactly as the agent receives it\n----- first message -----\n%s\n----- end -----\n", strings.TrimRight(r.message, "\n"))
	} else {
		fmt.Fprintf(w, "First message\n  %d characters: looptender's standing instructions for a loop, its words about the goal file, and the goal record with whatever working agreement, shared rules, memory and away lines this device holds for the loop. Type show to read every word the agent receives before you answer.\n", len([]rune(r.message)))
	}
	fmt.Fprintf(w, "Limits\n  %s\n", startGoalLimits(r.cfg))
	if r.foreground {
		fmt.Fprintln(w, "Supervisor\n  Runs in this terminal until you press Ctrl-C.")
	} else {
		fmt.Fprintln(w, "Supervisor\n  Runs in the background after this command ends. It does not restart after this computer restarts.")
	}
	if r.progress != "" {
		fmt.Fprintf(w, "Progress\n  %s\n  looptender writes it from its own records. It is in looptender's own folder, not in the project.\n", r.progress)
	}
	switch {
	case r.progressBeside != "" && r.progressBesideNote != "":
		fmt.Fprintf(w, "  %s\n  %s\n", r.progressBeside, r.progressBesideNote)
	case r.progressBeside != "":
		fmt.Fprintf(w, "  %s\n  A shorter text beside the goal file, changed only when the loop's state changes. It is the one file looptender writes outside its own folders, and text you add to it is overwritten.\n", r.progressBeside)
	}
	fmt.Fprintln(w)
}

func confirmStartGoal(e env, p initPrompter, r startGoalReview) error {
	printStartGoalReview(e.stdout, r)
	question := "Type yes to start the agent, or show to read the first message. Anything else cancels: "
	if r.wholeMessage {
		question = "Type yes to start the agent. Anything else cancels: "
	}
	for {
		if !p.flush() || !p.canSeeTypedAhead() {
			return errors.New("this terminal cannot throw away what was typed before the question, so the review cannot be answered safely here")
		}
		if err := e.ctx.Err(); err != nil {
			return err
		}
		fmt.Fprint(e.stdout, question)
		line, err := readInitLine(e.ctx, p.r)
		if err != nil && line == "" {
			fmt.Fprintln(e.stdout, "\nCancelled: no answer was read. Nothing was written and nothing started.")
			return errInitReviewDeclined
		}
		answer := strings.TrimSpace(line)
		switch {
		case answer == "yes":
			return nil
		case answer == "show" && !r.wholeMessage:
			fmt.Fprintf(e.stdout, "\n----- first message -----\n%s\n----- end -----\n%s\n\n", strings.TrimRight(r.message, "\n"), r.messageNote)
		default:
			fmt.Fprintln(e.stdout, "Cancelled: the answer was not yes. Nothing was written and nothing started.")
			return errInitReviewDeclined
		}
	}
}
