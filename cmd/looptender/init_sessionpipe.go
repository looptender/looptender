package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/userdir"
	"gopkg.in/yaml.v3"
)

var sessionIDAlone = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

func sessionpipeSinkLine(eventsFile string) string {
	return "sessionpipe sink add " + commandQuote("file:"+eventsFile) + " --tier 0 --name looptender"
}

func sessionpipeLoopName(session string) string {
	_, id, ok := config.SplitSessionpipeRef(session)
	if !ok {
		return "observed-session"
	}
	sum := sha256.Sum256([]byte(id))
	return "observed-session-" + hex.EncodeToString(sum[:4])
}

func printSessionpipePicker(w io.Writer, eventsFile string, now time.Time) []sessionpipe.Listed {
	l, err := sessionpipe.List(eventsFile, now)
	if err != nil {
		fmt.Fprintf(w, "No sessions are listed: %v.\n", err)
		return nil
	}
	if len(l.Sessions) == 0 {
		fmt.Fprintln(w, "No sessions are listed: the events file holds no session event yet.")
		return nil
	}
	fmt.Fprintln(w, "Sessions in the events file (ids, states and times only; titles and folders are not read):")
	for i, s := range l.Sessions {
		fmt.Fprintf(w, "  %2d. %s  %s  last seen %s\n", i+1, s.Session, s.State, s.LastSeen.Format("2006-01-02 15:04Z"))
	}
	if l.Partial {
		fmt.Fprintf(w, "The list is partial: it shows the newest %d sessions at most, from the end of the file.\n", sessionpipe.MaxListed)
	}
	return l.Sessions
}

type initSessionpipeReport struct {
	Memory        initMemoryReport `json:"memory"`
	SchemaVersion int              `json:"schemaVersion"`
	Version       string           `json:"version"`
	Outcome       string           `json:"outcome"`
	Loop          string           `json:"loop"`
	Adapter       string           `json:"adapter"`
	Observed      bool             `json:"observed"`
	Session       string           `json:"session"`
	SessionFrom   string           `json:"sessionFrom,omitempty"`
	EventsFile    string           `json:"eventsFile"`
	ConfigPath    string           `json:"configPath"`
	StateDir      string           `json:"stateDir"`
	SinkCommand   string           `json:"sinkCommand"`
	Next          []string         `json:"next"`
	ChatText      string           `json:"chatText"`
	Limitations   []string         `json:"limitations"`
	IdleSpacing   initIdleSpacing  `json:"idleSpacing"`
}

func setupSessionpipe(e env, o initOptions, session, eventsFile string, input io.Reader, visited map[string]bool, asJSON bool, lookPath func(string) (string, error)) int {
	fail := func(format string, args ...any) int {
		if o.memory != nil {
			e.errf("init: memory setup inputs unavailable")
			return exitUsage
		}
		e.errf("init: "+format, args...)
		return exitUsage
	}
	if !o.wakeWhenIdle {
		for _, f := range []string{"task", "task-file", "with-goal", "thread", "provider", "account-dir", "account", "group", "model", "routes", "fallback", "new-thread-provider", "project", "display-name", "succeeds", "succeeds-via", "accept-predecessor-hold", "decisions-record", "create-decisions-record", "no-decisions-record", "no-memory", "memory-dir", "no-memory-dir",
			"wake-every", "stall-after", "backoff", "max-nudges", "max-reprompts", "max-sends", "pr-backlog-repo", "pr-backlog-max-open"} {
			if visited[f] {
				return fail("--%s does not apply to --agent sessionpipe: an observed session is sent nothing and has no routes", f)
			}
		}
	}
	ask := !o.nonInteractive && !(o.wakeWhenIdle && o.dryRun)
	r := bufio.NewReader(input)
	p := initPrompter{e: e, r: r, terminal: o.terminal}
	if f, ok := input.(*os.File); ok && o.terminal {
		p.tty = f
	}
	chat := inChatShell()
	defaultsAtEnd := chat && !chatInputIsTerminal(input)
	var found chatSession
	if !visited["session"] {
		var err error
		if found, err = chatShellSession(); err != nil {
			if o.nonInteractive || defaultsAtEnd {
				return fail("%v; nothing was created", err)
			}
			fmt.Fprintf(e.stdout, "Setup does not propose a session: %v.\n", err)
		}
	}
	if o.nonInteractive && found.session != "" {
		session = found.session
		if !asJSON {
			fmt.Fprintf(e.stdout, "Session: %s (%s)\n", session, found.origin())
		}
	}
	if ask {
		question := func(flag, label, def string, value *string) error {
			if visited[flag] {
				return nil
			}
			fmt.Fprintf(e.stdout, "%s [%s]: ", label, def)
			s, err := readInitLine(e.ctx, r)
			if errors.Is(err, io.EOF) && defaultsAtEnd {
				fmt.Fprintln(e.stdout)
				err = nil
			}
			if err != nil {
				return fmt.Errorf("input ended; no setup written (use --non-interactive for scripts): %w", err)
			}
			if s = strings.TrimSpace(s); s == "" {
				s = def
			}
			*value = s
			return nil
		}
		if o.wakeWhenIdle {
			fmt.Fprintln(e.stdout, "An observed sessionpipe session that looptender wakes when it is idle. You see what it will send before anything is written.")
		} else {
			fmt.Fprintln(e.stdout, "An observed sessionpipe session: looptender reads its tier-0 events and never sends to, wakes or stops it.")
		}
		var listed []sessionpipe.Listed
		if !visited["session"] {
			if visited["events-file"] {
				listed = printSessionpipePicker(e.stdout, eventsFile, time.Now())
			} else if found.session == "" {
				fmt.Fprintln(e.stdout, "To pick the session from a list, run this again with --events-file <the tier-0 file sessionpipe already writes>.")
			}
		}
		if found.session != "" {
			fmt.Fprintf(e.stdout, "This chat's session is %s (%s).\n", found.session, found.origin())
		} else if !visited["session"] && len(listed) == 0 {
			fmt.Fprintln(e.stdout, "To find a Claude Code session's id, type this in that session: ! echo $CLAUDE_CODE_SESSION_ID. Then enter claude-code:<the id it prints>.")
		}
		label := "Session, as <harness>:<id> (session.id in `sessionpipe tail --tier 0 --json`)"
		if len(listed) > 0 {
			label = "Session, a number above or <harness>:<id>"
		}
		if err := question("session", label, found.session, &session); err != nil {
			return fail("%v", err)
		}
		if n, err := strconv.Atoi(session); err == nil && len(listed) > 0 {
			if n < 1 || n > len(listed) {
				return fail("there is no session %d in the list; nothing was created", n)
			}
			session = listed[n-1].Session
		}
		if err := question("name", "Loop name", sessionpipeLoopName(session), &o.name); err != nil {
			return fail("%v", err)
		}
	}
	if found.session != session {
		found = chatSession{}
	}
	if session == "" {
		return fail("--agent sessionpipe needs --session <harness>:<id>")
	}
	if o.name == "" {
		o.name = sessionpipeLoopName(session)
	}
	if err := initNameProblem(o.name); err != nil {
		return fail("%v", err)
	}
	if _, _, ok := config.SplitSessionpipeRef(session); !ok {
		if sessionIDAlone.MatchString(session) {
			return fail("--session needs the name of the agent's harness before the id: claude-code:%s for a Claude Code session, codex:%s for a Codex one; nothing was created", session, session)
		}
		return fail("--session must be <harness>:<id> as sessionpipe names the session, for example claude-code:8c132906-8c3f-4814-870a-afc3d05e1d2e")
	}
	var err error
	if o.directory == "" {
		if o.directory, err = userdir.Config("loops", o.name); err != nil {
			return fail("%v", err)
		}
	}
	if o.memory != nil {
		o.memoryOriginal = o.directory
		o.directory, _, _, err = initCreationPath(o.directory)
	} else {
		o.directory, err = canonicalFuturePath(o.directory)
	}
	if err != nil {
		return fail("%v", err)
	}
	if _, err := os.Lstat(o.directory); !errors.Is(err, os.ErrNotExist) {
		return fail("setup directory must be new: %s", o.directory)
	}
	if ask && !visited["events-file"] {
		def := filepath.Join(o.directory, "sessionpipe-events.jsonl")
		fmt.Fprintf(e.stdout, "Events file sessionpipe will write [%s]: ", def)
		s, err := readInitLine(e.ctx, r)
		if err != nil && !errors.Is(err, io.EOF) {
			return fail("input ended; no setup written: %v", err)
		}
		if eventsFile = strings.TrimSpace(s); eventsFile == "" {
			eventsFile = def
		}
	}
	if eventsFile == "" {
		eventsFile = filepath.Join(o.directory, "sessionpipe-events.jsonl")
	}
	if eventsFile, err = filepath.Abs(eventsFile); err != nil {
		return fail("%v", err)
	}
	target := map[string]any{"session": session, "events_file": eventsFile}
	loop := map[string]any{"name": o.name, "state_dir": filepath.Join(o.directory, "state"), "adapter": config.SessionpipeAdapter, "sessionpipe": target}
	files := map[string][]byte{}
	wakeSource := ""
	if o.wakeWhenIdle {
		text, source, err := wakeText(o)
		if err != nil {
			return fail("%v; no setup written", err)
		}
		files[wakeTextFile], wakeSource = text, source
		spacing, _ := setupIdleSpacing(false, false)
		target["send"] = config.SessionpipeSendWakeOnly
		loop["prompt_file"] = wakeTextFile
		loop["limits"] = config.Limits{MaxSends: o.maxSends}
		loop["progress"] = map[string]any{"idle_spacing": spacing}
	}
	if visited["interval"] {
		if o.interval < 10*time.Second {
			return fail("--interval must be at least 10s")
		}
		loop["daemon"] = config.Daemon{Interval: config.Duration{Duration: o.interval}}
	}
	if o.memory != nil {
		loop["memory"] = o.memory
	}
	b, err := yaml.Marshal(map[string]any{"version": 1, "loop": loop})
	if err != nil {
		return fail("%v", err)
	}
	cfg, err := config.Parse(b)
	if err != nil {
		return fail("%v", err)
	}
	cfgPath := filepath.Join(o.directory, config.FileName)
	if !separateEventsFile(eventsFile, cfgPath) {
		return fail("use a separate events file, away from the configuration and wake text")
	}
	sink := sessionpipeSinkLine(eventsFile)
	doctorCmd := initCommandPrefix() + " doctor -c " + commandQuote(cfgPath)
	startCmd := initCommandPrefix() + " start --foreground -c " + commandQuote(cfgPath)
	files[config.FileName] = b
	if o.wakeWhenIdle {
		wake, err := composedWake(cfg.Loop, files[wakeTextFile])
		if err != nil {
			return fail("%v; no setup written", err)
		}
		review, err := wakeReview(cfg.Loop, wake, wakeSource)
		if err != nil {
			return fail("%v; no setup written", err)
		}
		fmt.Fprintf(e.stdout, "\n%s\n", review)
		if o.dryRun {
			fmt.Fprintf(e.stdout, "Configuration, %s:\n\n%s\nDry run: no files written.\n", cfgPath, b)
			return exitOK
		}
		if !p.terminal || !p.flush() || !p.canSeeTypedAhead() {
			e.errf("init: confirm after the review in a terminal that can discard earlier input; no setup written")
			return exitFailed
		}
		fmt.Fprint(e.stdout, "Write this setup? Type yes to write it: ")
		answer, err := readInitLine(e.ctx, r)
		fmt.Fprintln(e.stdout)
		if err != nil || strings.TrimSpace(answer) != "yes" {
			e.errf("init: the answer was not yes; no setup written")
			return exitFailed
		}
	}
	if err := initMemoryPlan(&o, files); err != nil {
		e.errf("init: %v", err)
		return exitFailed
	}
	if !o.dryRun {
		if err := e.ctx.Err(); err != nil {
			e.errf("init: %v", err)
			return exitFailed
		}
		if _, err := writeSelectedInit(o, files, nil); err != nil {
			e.errf("init: %v", err)
			return exitFailed
		}
		initRecordRegistration(e, cfgPath)
	}
	if asJSON {
		r := initSessionpipeReport{Memory: memoryInitReport(o, runtime.GOOS), SchemaVersion: 1, Version: version, Outcome: "created", Loop: o.name, Adapter: config.SessionpipeAdapter, Observed: true,
			Session: session, SessionFrom: found.variable, EventsFile: eventsFile, ConfigPath: cfgPath, StateDir: cfg.Loop.StateDir, SinkCommand: sinkList,
			IdleSpacing: observedIdleSpacing(),
			Next:        []string{sinkList, doctorCmd, startCmd},
			ChatText:    chatText(cfg, currentShell(lookPath), cfgPath),
			Limitations: []string{sessionpipeObservedNotice, sinkHolds, sinkManual + " Only after these checks, run " + sink, "Setup runs no sessionpipe command and changes nothing in sessionpipe; the sink is yours to add.", "Error classes and usage limits are not read: sessionpipe sends them only above tier 0. A second, separate tier-1 file sink and sessionpipe.limits_file opt in; see docs/sessionpipe.md."}}
		if o.memory != nil {
			r.Limitations = append(r.Limitations, initMemoryPeriodicNotice)
		}
		if o.dryRun {
			r.Outcome = "dry_run"
		}
		enc := json.NewEncoder(e.stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(r); err != nil {
			return exitFailed
		}
		return exitOK
	}
	fmt.Fprintf(e.stdout, "Loop: %s\nTarget: %s\nEvents file: %s\nConfiguration: %s\nState: %s\n", o.name, cfg.Loop.Agent.Describe(), eventsFile, cfgPath, cfg.Loop.StateDir)
	fmt.Fprintln(e.stdout, observedNotice(o.wakeWhenIdle))
	if !o.wakeWhenIdle {
		fmt.Fprintln(e.stdout, observedIdleSpacing().Text)
	}
	fmt.Fprintf(e.stdout, "Checks: every %s (--interval sets it)\n", cfg.Loop.Daemon.Interval.Duration)
	printInitMemory(e.stdout, o)
	if o.dryRun {
		fmt.Fprintln(e.stdout, "Dry run: no files written.")
		return exitOK
	}
	sh := currentShell(lookPath)
	if chat {
		printChatShellSteps(e.stdout, sh, cfg, cfgPath, sink)
		return exitOK
	}
	result := sinkLeftToPerson
	if sinkOffered(o, asJSON, input) {
		result = offerSink(e, p, lookPath, eventsFile, cfgPath)
	}
	type step struct {
		text     string
		commands []string
	}
	var steps []step
	if result != sinkInPlace {
		commands := []string{sinkList}
		if result == sinkLeftToPerson {
			commands = append(commands, "\nOnly after checking the list and file access:", sink)
		}
		steps = append(steps, step{sinkStep(result), commands})
	}
	start := "Start supervision (nothing is ever sent to the session):"
	if o.wakeWhenIdle {
		steps = append(steps, step{"Let sessionpipe deliver the wakes (looptender runs neither; until both are done nothing reaches the session):", []string{wakeAskOn, wakeAllowFolder}})
		start = "Start supervision (from then on the session is sent a wake when it is idle):"
	}
	steps = append(steps, step{"Check the setup; each failed check says what to do next:", []string{sh.command(cfgPath, "doctor")}}, step{start, []string{sh.command(cfgPath, "start", "--foreground")}})
	fmt.Fprintf(e.stdout, "Created private setup. %s steps to try it:\n", map[int]string{2: "Two", 3: "Three", 4: "Four"}[len(steps)])
	for i, s := range steps {
		printInitStep(e.stdout, strconv.Itoa(i+1)+". "+s.text, s.commands...)
	}
	fmt.Fprintln(e.stdout, "That runs until you press Ctrl-C or close the terminal. Use --background instead of --foreground to keep it running after the terminal closes.")
	if serviceInstallCommand(cfgPath) != nil {
		printInitStep(e.stdout, "Or, instead of start, keep checks running across restarts with a service. It does not enable the loop, so enable it first:",
			sh.command(cfgPath, "enable"), sh.command(cfgPath, "service", "install"))
	}
	printInitStep(e.stdout, "To see what the session is doing, from any terminal:", sh.command(cfgPath, "status"))
	printLanesAreOff(e.stdout, cfg, sh, cfgPath)
	printChatText(e.stdout, chatPasteHeading, cfg, sh, cfgPath)
	return exitOK
}
