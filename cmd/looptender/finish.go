package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/snapshot"
	"gopkg.in/yaml.v3"
)

const (
	finishUsage     = "usage: looptender finish LOOP | -c looptender.yaml [--task TEXT | --task-file FILE --max-sends N] [--max-active N --max-per-day N [--lane-repo DIR --lane-model MODEL]]"
	finishLaneRoute = "lane-claude"
	finishWakesHow  = "add --task-file FILE (the text each wake sends) and --max-sends N"
	finishLanesHow  = "add --max-active N, --max-per-day N, --lane-repo DIR and --lane-model MODEL"
)

var finishGOOS = runtime.GOOS

var finishSupervision = func(ctx context.Context, stateDir string) (running, installed bool) {
	return inspectDaemon(ctx, stateDir, version, false).State == "responsive", serviceInstalledFor(stateDir)
}

type finishPart struct {
	title  string
	chosen bool
	write  func(io.Writer) error
	shown  string
}

type finishEnableKey struct{}

type finishSetup struct {
	checkDestination func() error
	supervisor       bool
	service          bool
	folder           os.FileInfo
	enabled          bool
	reviewedLanes    nativelane.File
	reload           func(string) (*config.Config, error)

	cfg       *config.Config
	raw       []byte
	program   string
	wakeText  []byte
	wakeInfo  os.FileInfo
	wakeFrom  string
	maxSends  int64
	laneRepo  string
	laneModel string
	maxActive int
	maxPerDay int
	provider  string

	sink, wakes, lanes, on *finishPart
}

func turnLoopOn(e env, cfg *config.Config, note string, takeOver bool) int {
	code := controlCmd(e, cfg, "enable", note, takeOver)
	if code == exitOK {
		noteSupervisor(cfg)
		publishEnabledLoop(e, cfg)
	}
	return code
}

func finishCommand(e env, args []string, input io.Reader, lookPath func(string) (string, error), run doctorRun) int {
	name := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("finish", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	path := fs.String("c", "", configFlagHelp("path to the config file"))
	var o initOptions
	fs.StringVar(&o.task, "task", "", "the text each wake sends")
	fs.StringVar(&o.taskFile, "task-file", "", "a file with the text each wake sends")
	s := &finishSetup{reload: config.Load}
	fs.Int64Var(&s.maxSends, "max-sends", 0, "wakes sent before the loop holds for you")
	fs.StringVar(&s.laneRepo, "lane-repo", "", "absolute path of the repository lanes work in")
	fs.StringVar(&s.laneModel, "lane-model", "", "the model Claude Code lanes run on")
	fs.IntVar(&s.maxActive, "max-active", 0, "lanes that may run at once (1-50)")
	fs.IntVar(&s.maxPerDay, "max-per-day", 0, "lanes that may be started in any 24 hours (1-500)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	if fs.NArg() != 0 || (name != "" && visited["c"]) {
		e.errf("%s", finishUsage)
		return exitUsage
	}
	refuse := func(format string, a ...any) int {
		e.errf("finish refused, nothing changed: "+format, a...)
		return exitFailed
	}
	switch {
	case !startFirstSessionByPerson() || fromAgentSession():
		return refuse("a person runs it from an ordinary terminal outside BB. This check is cooperative, not proof of a person")
	case inChatShell():
		return refuse("this is a chat's own shell. Run the same command in a terminal of your own")
	case !initInputIsTerminal(input):
		return refuse("it needs a terminal, where a person reads the review and types yes")
	case finishGOOS == "windows":
		return refuse("finish does not run on Windows. It needs a terminal that can discard input typed ahead, which Looptender has on macOS and Linux only. Follow the steps init printed instead")
	}
	lanesRequested := visited["lane-repo"] || visited["lane-model"] || visited["max-active"] || visited["max-per-day"]
	if lanesRequested && !lanesEnableByPerson() {
		return refuse("turning lanes on requires the same person check as lanes enable")
	}
	if name != "" {
		p, err := registeredConfigPath(name, "")
		if err != nil {
			return refuse("%v. Or name its configuration with -c", err)
		}
		*path = p
	} else if !configDefault(e, "finish", fs, path) {
		return exitUsage
	}
	cfg, err := config.Load(*path)
	if err != nil {
		return refuse("config: %v", err)
	}
	s.cfg = cfg
	if _, _, ok := observedSessionRef(cfg); !ok {
		return refuse("loop %s does not observe a Sessionpipe session", cfg.Loop.Name)
	}
	if s.raw, err = os.ReadFile(cfg.Path()); err != nil {
		return refuse("config: %v", err)
	}
	if refuseChangedConfig(e, cfg, "finish") || refuseReplacedStateFolder(e, cfg, "finish") {
		return exitFailed
	}
	if s.folder, err = snapshot.Stat(cfg.Loop.StateDir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return refuse("%v", err)
	}
	if _, archived := archivedNow(cfg.Loop.StateDir); archived {
		return refuse("loop %s is archived", cfg.Loop.Name)
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil {
		return refuse("the loop's control record cannot be read: %v", err)
	}
	s.enabled = ctl.Enabled
	if finishHeld(ctl) {
		held := ctl
		held.Enabled = true
		return refuse("loop %s is not new, it is %s, and finish does not change that", cfg.Loop.Name, held.Summary())
	}
	if !checkSecondLoop(e, cfg, "finish", false) {
		return exitFailed
	}
	if code, ok := refuseStartForSuccession(e, cfg, "finish", false); !ok {
		return code
	}
	if err := s.readWakes(o, visited); err != nil {
		e.errf("finish: %v; nothing changed", err)
		return exitUsage
	}
	if lanesRequested {
		if err := s.readLanes(visited); err != nil {
			e.errf("finish: %v; nothing changed", err)
			return exitUsage
		}
	}
	s.supervisor, s.service = finishSupervision(e.ctx, cfg.Loop.StateDir)
	if s.editsConfig() {
		if ctl.Enabled {
			return refuse("loop %s is already on, and finish changes the configuration only before that. Change it by hand, as docs/sessionpipe.md and docs/native-lanes.md show", cfg.Loop.Name)
		}
		if s.supervisor {
			return refuse("a supervisor for loop %s is running, and the configuration must not change under it. Stop it first", cfg.Loop.Name)
		}
	}
	p := initPrompter{terminal: true, r: bufio.NewReader(input), e: e}
	p.tty, _ = input.(*os.File)
	return s.ask(e, p, ctl.Enabled, lookPath, run)
}

func (s *finishSetup) readWakes(o initOptions, visited map[string]bool) error {
	if !visited["task"] && !visited["task-file"] && !visited["max-sends"] {
		return nil
	}
	switch {
	case s.cfg.Loop.Agent.WakesObserved():
		return errors.New("this loop already wakes its session, so --task, --task-file and --max-sends do not apply")
	case visited["task"] && visited["task-file"]:
		return errors.New("choose --task or --task-file, not both")
	case !visited["task"] && !visited["task-file"]:
		return errors.New("wakes need --task or --task-file: the text each wake sends")
	case s.maxSends < 1:
		return errors.New("wakes need --max-sends N, 1 or more: the loop holds for you after that many sends")
	case s.cfg.Loop.Prompt != "" || s.cfg.Loop.PromptFile != "":
		return errors.New("the configuration already names a prompt, which finish does not replace")
	}
	if _, err := os.Lstat(s.wakeFile()); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s already exists, and finish does not replace it", s.wakeFile())
	}
	var err error
	if s.wakeText, s.wakeFrom, err = wakeText(o); err != nil {
		return err
	}
	s.wakes = &finishPart{title: "Wake the session when it is idle", chosen: true}
	return nil
}

func (s *finishSetup) wakeFile() string {
	return filepath.Join(filepath.Dir(s.cfg.Path()), wakeTextFile)
}

func (s *finishSetup) readLanes(visited map[string]bool) error {
	if harness, _, _ := observedSessionRef(s.cfg); harness != claudeCodeHarness {
		return errors.New("lanes for an observed session need a Claude Code session")
	}
	f, _, err := nativelane.Load(s.cfg.Loop.StateDir)
	if err != nil {
		return fmt.Errorf("the lanes record cannot be read: %w", err)
	}
	s.reviewedLanes = f
	if f.Enabled {
		return errors.New("lanes are already on for this loop; lanes enable changes their limits")
	}
	if err := nativelane.ValidCaps(s.maxActive, s.maxPerDay); err != nil {
		return err
	}
	if len(s.cfg.Loop.LaneRoutes) > 0 {
		if visited["lane-repo"] || visited["lane-model"] {
			return errors.New("the configuration already has lane routes, so --lane-repo and --lane-model do not apply")
		}
		if s.provider, err = observedLaneProvider(s.cfg); err != nil {
			return err
		}
		if s.provider == "" {
			return errors.New("the lane routes are on more than one provider; use lanes enable with --provider")
		}
	} else {
		if s.laneModel = strings.TrimSpace(s.laneModel); s.laneRepo == "" || s.laneModel == "" {
			return errors.New("lanes need --lane-repo DIR and --lane-model MODEL: where they work and on which model")
		}
		if !filepath.IsAbs(s.laneRepo) {
			return errors.New("--lane-repo must be an absolute path")
		}
		if _, err := os.Stat(filepath.Join(s.laneRepo, ".git")); err != nil {
			return errors.New("--lane-repo is not the top folder of a Git repository")
		}
		s.provider = claudeCodeHarness
	}
	s.lanes = &finishPart{title: "Turn lanes on, for work in parallel", chosen: true}
	return nil
}

func (s *finishSetup) addsLaneRoute() bool {
	return s.lanes != nil && len(s.cfg.Loop.LaneRoutes) == 0
}

func (s *finishSetup) editsConfig() bool {
	return s.wakes != nil || s.addsLaneRoute()
}

func (s *finishSetup) edited(wakes, laneRoute bool) ([]byte, *config.Config, error) {
	next := s.raw
	if wakes || laneRoute {
		var doc yaml.Node
		if err := yaml.Unmarshal(s.raw, &doc); err != nil {
			return nil, nil, err
		}
		loop := yamlMapValue(yamlRoot(&doc), "loop")
		if loop == nil || loop.Kind != yaml.MappingNode {
			return nil, nil, errors.New("the configuration is written in a way finish cannot change")
		}
		var err error
		if wakes {
			spacing, _ := setupIdleSpacing(false, false)
			err = errors.Join(
				finishSet(loop, config.SessionpipeSendWakeOnly, "sessionpipe", "send"),
				finishSet(loop, wakeTextFile, "prompt_file"),
				finishSet(loop, s.maxSends, "limits", "max_sends"),
				finishSet(loop, spacing, "progress", "idle_spacing"))
		}
		if laneRoute {
			repos := slices.Clone(s.cfg.Loop.Progress.Repositories)
			if !slices.Contains(repos, s.laneRepo) {
				repos = append(repos, s.laneRepo)
			}
			route := map[string]any{"id": finishLaneRoute, "adapter": "claude", "claude": map[string]any{"workdir": s.laneRepo, "model": s.laneModel}}
			err = errors.Join(err,
				finishSet(loop, repos, "progress", "repositories"),
				finishSet(loop, []any{route}, "lane_routes"))
		}
		if err != nil {
			return nil, nil, err
		}
		if next, err = limitsWriteYAML(&doc, s.raw); err != nil {
			return nil, nil, err
		}
	}
	cfg, err := config.LoadReviewed(s.cfg.Path(), map[config.SourceKind][]byte{config.SourceConfig: next})
	if err != nil {
		return nil, nil, fmt.Errorf("the configuration would not be valid: %w", err)
	}
	return next, cfg, nil
}

func finishSet(m *yaml.Node, value any, keys ...string) error {
	for _, key := range keys[:len(keys)-1] {
		child := yamlMapValue(m, key)
		if child == nil {
			child = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			yamlMapSet(m, key, child)
		}
		if child.Kind != yaml.MappingNode {
			return fmt.Errorf("the configuration's %s is written in a way finish cannot change", key)
		}
		m = child
	}
	var n yaml.Node
	if err := n.Encode(value); err != nil {
		return err
	}
	yamlMapSet(m, keys[len(keys)-1], &n)
	return nil
}

func (s *finishSetup) review(enabled bool) ([]*finishPart, error) {
	var parts []*finishPart
	events := s.cfg.Loop.Agent.Sessionpipe.EventsFile
	if s.program != "" {
		s.sink = &finishPart{title: "Let sessionpipe write this loop's events file", chosen: true, write: func(w io.Writer) error {
			fmt.Fprintf(w, "Runs once:        %s\n", sessionpipeSinkLine(events))
			printSinkFacts(w, events)
			return nil
		}}
		parts = append(parts, s.sink)
	}
	if _, _, err := s.edited(s.wakes != nil, s.addsLaneRoute()); err != nil {
		return nil, err
	}
	if s.wakes != nil {
		s.wakes.write = func(w io.Writer) error {
			_, chosen, err := s.edited(true, s.lanes.wanted() && s.addsLaneRoute())
			if err != nil {
				return err
			}
			wake, err := composedWake(chosen.Loop, s.wakeText)
			if err != nil {
				return err
			}
			text, err := wakeReview(chosen.Loop, wake, s.wakeFrom)
			if err != nil {
				return err
			}
			fmt.Fprint(w, text)
			fmt.Fprintf(w, "Changes:      sessionpipe.send, prompt_file, limits.max_sends and\n              progress.idle_spacing in the loop's configuration, and the new file\n              %s\n", s.wakeFile())
			return nil
		}
		parts = append(parts, s.wakes)
	}
	if s.lanes != nil {
		s.lanes.write = func(w io.Writer) error {
			_, chosen, err := s.edited(s.wakes.wanted(), s.addsLaneRoute())
			if err != nil {
				return err
			}
			routes := lanesReviewRoutes(chosen, s.provider)
			if !slices.ContainsFunc(routes, func(r lanesReviewRoute) bool { return r.err == nil }) {
				return fmt.Errorf("no lane route of this loop can run %s lanes", s.provider)
			}
			if s.addsLaneRoute() {
				fmt.Fprintf(w, "Changes: lane_routes and progress.repositories in the loop's configuration.\nA lane works on a branch of its own, from %s.\n", s.laneRepo)
			}
			fmt.Fprintln(w, "Before enabling lanes, Looptender refuses and removes earlier pending lane requests. Those removals remain even if enabling fails.")
			lanesWriteReview(w, chosen, s.provider, false, routes, s.maxActive, s.maxPerDay, nativelane.GitOptions{})
			return nil
		}
		parts = append(parts, s.lanes)
	}
	if !enabled {
		s.on = &finishPart{title: "Turn the loop on", chosen: true, write: func(w io.Writer) error {
			sends := s.cfg.Loop.Agent.WakesObserved() || s.wakes.wanted()
			if loop := s.cfg.Loop; loop.Agent.WakesObserved() {
				first, most := loop.Progress.IdleSpacingWaits()
				fmt.Fprintf(w, "This loop will SEND to a session. Wakes are already configured for %s.\n", loop.Agent.Sessionpipe.Session)
				if loop.Limits.MaxSends > 0 {
					fmt.Fprintf(w, "Enabling allows up to %d sends.\n", loop.Limits.MaxSends)
				} else {
					fmt.Fprintln(w, "There is no send count limit.")
				}
				fmt.Fprintf(w, "Idle spacing ranges from %s to %s.\n", first, most)
				if loop.Limits.Deadline != "" {
					fmt.Fprintf(w, "Deadline: %s\n", loop.Limits.Deadline)
				}
			}
			fmt.Fprintln(w, "Records the observed session and registers the loop on this device.")
			fmt.Fprintln(w, "Changes the loop's own control record.")
			switch {
			case s.supervisor:
				fmt.Fprintln(w, "A supervisor for this loop is running now, so its checks begin at that")
				fmt.Fprintln(w, "supervisor's next check, with no further step of yours.")
			case s.service:
				fmt.Fprintln(w, "This loop's service is installed and no supervisor answered just now. Its")
				fmt.Fprintln(w, "checks begin when the service starts one, with no further step of yours.")
			default:
				fmt.Fprintln(w, "No supervisor runs for this loop and no service is installed for it. Its")
				fmt.Fprintln(w, "checks begin once its supervisor runs, and starting that stays your step:")
				fmt.Fprintln(w, "the command is printed at the end.")
			}
			if sends && (s.supervisor || s.service) {
				fmt.Fprintln(w, "Sends to the session may begin at the next check.")
			}
			fmt.Fprintf(w, "To undo it: %s disable -c %s\n", initCommandPrefix(), commandQuote(s.cfg.Path()))
			return nil
		}}
		parts = append(parts, s.on)
	}
	return parts, nil
}

func (s *finishSetup) ask(e env, reader initPrompter, enabled bool, lookPath func(string) (string, error), run doctorRun) int {
	events := s.cfg.Loop.Agent.Sessionpipe.EventsFile
	var found bytes.Buffer
	program, sink := sinkToOffer(env{e.ctx, &found, e.stderr}, lookPath, events, s.cfg.Path())
	if !separateEventsFile(events, s.cfg.Path()) {
		e.errf("finish needs a separate events file")
		return exitFailed
	}
	if program != "" {
		s.checkDestination = reviewSinkDestination(events)
		if s.checkDestination == nil {
			e.errf("finish could not check the events file")
			return exitFailed
		}
	}
	s.program = program
	parts, err := s.review(enabled)
	if err != nil {
		e.errf("finish refused, nothing changed: %v", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "Finish the setup of loop %s\nSession:        %s\nConfiguration:  %s\n\n", s.cfg.Loop.Name, s.cfg.Loop.Agent.Sessionpipe.Session, s.cfg.Path())
	if found.Len() > 0 {
		fmt.Fprintf(e.stdout, "%s\n", found.String())
	}
	if enabled {
		fmt.Fprintf(e.stdout, "The loop is already on.\n\n")
	}
	if _, err := lookPath("sessionpipe"); err == nil {
		fmt.Fprintf(e.stdout, "To prepare this review, finish ran %s, which changes nothing.\n\n", sinkList)
	}
	for i, p := range parts {
		text, err := p.text()
		if err != nil {
			e.errf("finish refused, nothing changed: %v", err)
			return exitFailed
		}
		p.shown = text
		fmt.Fprintf(e.stdout, "%d. %s\n\n   %s\n\n", i+1, p.title, text)
	}
	if s.folder == nil && (s.wakes != nil || s.lanes != nil || s.on != nil) {
		fmt.Fprintf(e.stdout, "Any part but the sink also creates the loop's state folder, which is missing:\n  %s\n\n", s.cfg.Loop.StateDir)
	}
	s.printNotIncluded(e.stdout)
	if len(parts) > 0 {
		if ok := finishAnswer(e, reader, parts); !ok {
			fmt.Fprintln(e.stdout, "Nothing was changed.")
			return exitFailed
		}
		var code int
		if sink, code = s.apply(e, sink); code != exitOK {
			return code
		}
	}
	return s.close(e, sink, lookPath, run)
}

func (s *finishSetup) printNotIncluded(w io.Writer) {
	if s.wakes == nil && !s.cfg.Loop.Agent.WakesObserved() {
		fmt.Fprintf(w, "Not included: wakes. To include them, run this again and %s.\n", finishWakesHow)
	}
	if harness, _, _ := observedSessionRef(s.cfg); s.lanes == nil && harness == claudeCodeHarness {
		if f, _, err := nativelane.Load(s.cfg.Loop.StateDir); err == nil && !f.Enabled {
			how := finishLanesHow
			if len(s.cfg.Loop.LaneRoutes) > 0 {
				how = "add --max-active N and --max-per-day N"
			}
			fmt.Fprintf(w, "Not included: lanes. To include them, run this again and %s.\n", how)
		}
	}
	fmt.Fprintln(w)
}

func finishAnswer(e env, reader initPrompter, parts []*finishPart) bool {
	for {
		if !reader.flush() || !reader.canSeeTypedAhead() {
			e.errf("finish requires a terminal that can discard earlier answers")
			return false
		}
		var in, out []string
		for i, p := range parts {
			if p.chosen {
				in = append(in, strconv.Itoa(i+1))
			} else {
				out = append(out, strconv.Itoa(i+1))
			}
		}
		if len(in) == 0 {
			fmt.Fprint(e.stdout, "Every part is left out. Type a part's number to put it back; any other answer changes nothing: ")
		} else {
			left := ""
			if len(out) > 0 {
				left = " Left out: " + strings.Join(out, ", ") + "."
			}
			fmt.Fprintf(e.stdout, "To do: %s.%s\nType yes to do it. Type a part's number to leave it out or put it back; any other answer changes nothing: ", strings.Join(in, ", "), left)
		}
		line, err := readInitLine(e.ctx, reader.r)
		fmt.Fprintln(e.stdout)
		if err != nil {
			return false
		}
		line = strings.TrimSpace(line)
		if line == "yes" && len(in) > 0 {
			return true
		}
		n, err := strconv.Atoi(line)
		if err != nil || n < 1 || n > len(parts) {
			return false
		}
		parts[n-1].chosen = !parts[n-1].chosen
		for i, p := range parts {
			if !p.chosen {
				continue
			}
			text, err := p.text()
			if err != nil {
				e.errf("finish refused: with that choice part %d cannot be done: %v", i+1, err)
				return false
			}
			if text != p.shown {
				p.shown = text
				fmt.Fprintf(e.stdout, "With that choice, part %d now reads:\n\n%d. %s\n\n   %s\n\n", i+1, i+1, p.title, text)
			}
		}
	}
}

func (p *finishPart) text() (string, error) {
	var b bytes.Buffer
	if err := p.write(&b); err != nil {
		return "", err
	}
	return strings.ReplaceAll(strings.TrimRight(b.String(), "\n"), "\n", "\n   "), nil
}

func (p *finishPart) wanted() bool { return p != nil && p.chosen }

func finishHeld(f control.File) bool {
	return f.Stop || f.Paused || f.AwaitingUser || f.Completed || f.SupersededBy != ""
}

func (s *finishSetup) checkControl(f control.File) error {
	if finishHeld(f) || f.Enabled != s.enabled {
		return errors.New("the loop's controls changed while you read the review")
	}
	if err := archivedRefusal(s.cfg, "finish", f); err != nil {
		return err
	}
	if holds, err := holdsFor(s.cfg.Path(), s.cfg); err != nil {
		return err
	} else if len(holds) > 0 {
		return errors.New("the loop has a saved hold")
	}
	return s.checkSources()
}

func (s *finishSetup) checkSources() error {
	if s.wakeInfo != nil {
		if err := s.checkWakeFile(); err != nil {
			return err
		}
	}
	if err := s.cfg.CheckSources(); err != nil {
		return fmt.Errorf("configuration changed while you read the review: %w", err)
	}
	sum, ok := s.cfg.SourceSum(s.cfg.Path())
	if !ok || sum != fmt.Sprintf("%x", sha256.Sum256(s.raw)) {
		return errors.New("the configuration no longer matches the review")
	}
	now, err := snapshot.Stat(s.cfg.Loop.StateDir)
	if s.folder == nil && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || s.folder == nil || !os.SameFile(s.folder, now) {
		return errors.New("the loop's state folder changed while you read the review")
	}
	return nil
}

func (s *finishSetup) checkLaneRecord(f nativelane.File) error {
	if f.Enabled || !reflect.DeepEqual(f, s.reviewedLanes) {
		return errors.New("the lanes record changed while you read the review")
	}
	return nil
}

func (s *finishSetup) check() error {
	dir := s.cfg.Loop.StateDir
	if s.lanes.wanted() {
		f, _, err := nativelane.Load(dir)
		if err != nil {
			return err
		}
		if err := s.checkLaneRecord(f); err != nil {
			return err
		}
	}
	return s.checkLoop()
}

func (s *finishSetup) checkLoop() error {
	ctl, err := control.Load(s.cfg.Loop.StateDir)
	if err != nil {
		return err
	}
	return s.checkControl(ctl)
}

func (s *finishSetup) apply(e env, sink sinkResult) (sinkResult, int) {
	stopped := func(what string) int {
		e.errf("finish stopped: %s. What is reported as done above stays; nothing after it was tried. Run finish again to see what is left", what)
		return exitFailed
	}
	if err := s.check(); err != nil {
		return sink, stopped(err.Error())
	}
	if err := startSuccessionGuard(s.cfg); err != nil {
		return sink, stopped(err.Error())
	}
	if msg := refuseSecondLoop(s.cfg, findOtherLoops(s.cfg), "finish"); msg != "" {
		return sink, stopped(msg)
	}
	dir := s.cfg.Loop.StateDir
	if s.folder == nil && (s.wakes.wanted() || s.lanes.wanted() || s.on.wanted()) {
		if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
			return sink, stopped(err.Error())
		}
		if err := os.Mkdir(dir, 0700); err != nil {
			return sink, stopped(err.Error())
		}
		var err error
		if s.folder, err = snapshot.Stat(dir); err != nil {
			return sink, stopped(err.Error())
		}
	}
	wakes, laneRoute := s.wakes.wanted(), s.lanes.wanted() && s.addsLaneRoute()
	if wakes || laneRoute {
		lease, err := lock.AcquireNamedShared(dir, lock.Daemon)
		if err != nil {
			return sink, stopped("cannot rule out a running supervisor: " + err.Error())
		}
		defer lease.Release()
	}
	if s.sink.wanted() {
		if sink = runSinkAdd(e, s.program, s.cfg.Loop.Agent.Sessionpipe.EventsFile, s.cfg.Path(), func() error {
			if err := s.check(); err != nil {
				return err
			}
			return s.checkDestination()
		}); sink != sinkInPlace {
			return sink, stopped("the sink is not confirmed")
		}
	}
	if wakes || laneRoute {
		if err := s.writeConfig(e.stdout, wakes, laneRoute); err != nil {
			return sink, stopped(err.Error())
		}
	}
	if s.lanes.wanted() {
		if err := s.check(); err != nil {
			return sink, stopped(err.Error())
		}
		guard := func(f nativelane.File) error {
			if err := s.checkLaneRecord(f); err != nil {
				return err
			}
			return s.checkLoop()
		}
		if lanesTurnOn(e, s.cfg, s.provider, s.maxActive, s.maxPerDay, nativelane.GitOptions{}, guard) != exitOK {
			return sink, stopped("lanes are not confirmed on")
		}
	}
	if s.on.wanted() {
		if err := s.checkSources(); err != nil {
			return sink, stopped(err.Error())
		}
		if running, installed := finishSupervision(e.ctx, dir); running != s.supervisor || installed != s.service {
			return sink, stopped("a supervisor or a service for this loop appeared or went away while you read the review")
		}
		e.ctx = context.WithValue(e.ctx, finishEnableKey{}, s.checkControl)
		var saved bool
		if controlCmdIn(e, s.cfg, "enable", "", false, false, &saved, false) != exitOK {
			if saved {
				return sink, stopped("enable was saved and a supervisor can send configured wakes, but recording the change failed. The session and registry steps were skipped. Check status before continuing")
			}
			return sink, stopped("enable was not confirmed. Check status before continuing")
		}
		admitFirstSessionByPerson(s.cfg, firstSessionByFinish)
		if err := noteSupervisor(s.cfg); err != nil {
			return sink, stopped("enable was saved, but recording the observed session failed. Registration was skipped. Check status and the session folder before continuing")
		}
		if !publishEnabledLoop(e, s.cfg) {
			return sink, stopped("enable was saved and the observed session was recorded, but registration failed. Check status and use registry add to restore visibility")
		}
	}
	return sink, exitOK
}

func (s *finishSetup) writeConfig(w io.Writer, wakes, laneRoute bool) error {
	l, err := lock.Acquire(s.cfg.Loop.StateDir)
	if err != nil {
		return err
	}
	defer l.Release()
	if err := s.check(); err != nil {
		return err
	}
	next, reviewed, err := s.edited(wakes, laneRoute)
	if err != nil {
		return err
	}
	if wakes {
		if err := s.check(); err != nil {
			return err
		}
		if err := s.writeWakeFile(); err != nil {
			return err
		}
		fmt.Fprintf(w, "Done: wake text saved in %s. It stays there if a later step fails.\n", s.wakeFile())
	}
	if err = s.check(); err == nil {
		err = replaceFile(s.cfg.Path(), next)
	}
	if err != nil {
		return err
	}
	fmt.Fprintln(w, "Done: the configuration is changed.")
	cfg, err := s.reload(s.cfg.Path())
	if err != nil {
		return fmt.Errorf("the configuration was written but cannot be loaded: %w", err)
	}
	if cfg.SourcesDigest() != reviewed.SourcesDigest() {
		return errors.New("the configuration changed during reload")
	}
	if cfg.Loop.StateDir != s.cfg.Loop.StateDir {
		return errors.New("the state folder changed after writing the configuration")
	}
	s.cfg, s.raw = cfg, next
	return s.check()
}

func (s *finishSetup) writeWakeFile() error {
	path := s.wakeFile()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	s.wakeInfo, err = f.Stat()
	if err == nil {
		_, err = f.Write(s.wakeText)
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("the new wake file may be incomplete. Inspect %s before continuing: %w", path, err)
	}
	return s.checkWakeFile()
}

func (s *finishSetup) checkWakeFile() error {
	path := s.wakeFile()
	changed := fmt.Errorf("the wake file changed or cannot be verified. Inspect %s before continuing", path)
	f, err := snapshot.OpenRegular(path)
	if err != nil {
		return changed
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(info, s.wakeInfo) {
		return changed
	}
	data, err := snapshot.ReadWithin(f, path, int64(len(s.wakeText)))
	if err != nil || !bytes.Equal(data, s.wakeText) {
		return changed
	}
	current, err := snapshot.Lstat(path)
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(current, s.wakeInfo) {
		return changed
	}
	return nil
}

func (s *finishSetup) close(e env, sink sinkResult, lookPath func(string) (string, error), run doctorRun) int {
	cfgPath := s.cfg.Path()
	sh := currentShell(lookPath)
	fmt.Fprintf(e.stdout, "\nWhat doctor says now (offline). External commands are skipped:\n\n")
	doctor(e, []string{"-c", cfgPath, "--offline"}, run)
	fmt.Fprintf(e.stdout, "\nWhat is left for you, in this terminal. Looptender runs none of it:\n\n")
	if sink != sinkInPlace {
		commands := []string{sinkList}
		if sink == sinkLeftToPerson {
			commands = append(commands, "\nOnly after checking the list and file access:", sessionpipeSinkLine(s.cfg.Loop.Agent.Sessionpipe.EventsFile))
		}
		printInitStep(e.stdout, sinkStep(sink), commands...)
	}
	if s.cfg.Loop.Agent.WakesObserved() {
		printInitStep(e.stdout, "Let sessionpipe deliver the wakes, if you have not yet; until both are done nothing reaches the session:", wakeAskOn, wakeAllowFolder)
	}
	ctl, err := control.Load(s.cfg.Loop.StateDir)
	if err != nil || !ctl.Enabled {
		printInitStep(e.stdout, "Turn the loop on:", sh.command(cfgPath, "enable"))
	}
	if serviceInstallCommand(cfgPath) != nil {
		printInitStep(e.stdout, "Keep its checks running, also across restarts, if you have not yet:", sh.command(cfgPath, "service", "install"))
	} else {
		printInitStep(e.stdout, "Keep its checks running after the terminal closes, if you have not yet:", sh.command(cfgPath, "start", "--background"))
	}
	printChatText(e.stdout, chatPasteHeading, s.cfg, sh, cfgPath)
	return exitOK
}
