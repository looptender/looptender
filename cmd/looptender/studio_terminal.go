package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/owneronly"
	"github.com/looptender/looptender/internal/winbatch"
)

const (
	studioTerminalRefusal   = "refused: apart from Ask, Studio is read-only on Windows. Use looptender commands in a terminal to change something, for example looptender pause or looptender stop."
	studioTerminalNoChanges = "--allow-changes is not available on Windows yet, where Studio is read-only, so nothing was started. Use looptender commands in a terminal to change something."
	studioTerminalNoClassic = "--classic: Studio does not serve the old panel page, so nothing was opened. looptender dock serves it on Windows, read-only."
	studioTerminalNoProcess = "on Windows, Studio runs in the terminal that started it and has no background process. Press Ctrl-C in that terminal to stop it."
	studioTerminalNoPanel   = "--panel-directory has no use on Windows, where Studio has no background process."
)

type studioTerminal struct {
	secret      []byte
	caller      string
	filesServed bool
}

func (t *studioTerminal) formValue(session string) string { return panelFormValue(t.secret, session) }

func (t *studioTerminal) askRefusal() string {
	switch {
	case t.caller != "":
		return "this Studio was started from " + t.caller + ", not a person's terminal; run looptender studio in your own terminal"
	case t.filesServed:
		return "this Studio serves its pages from a directory; run looptender studio without --studio-dir"
	}
	return "this session was not opened from the terminal that runs Studio"
}

func studioTerminalCaller(lookup func(string) (string, bool), ancestors func() bool) string {
	for _, marker := range completionMarkers {
		if _, set := lookup(marker); set {
			return "a BB thread or a supervised session"
		}
	}
	if ancestors() {
		return "a program that a BB thread or a supervised session started, or one Looptender could not check"
	}
	return ""
}

var studioTerminalAncestors = func() bool {
	return peerChainAgent(studioTerminalProcesses, os.Getpid(), os.Getuid())
}

func studioReadOnlyRefusal() string {
	if !panelSupported() {
		return studioTerminalRefusal
	}
	return "refused: this panel is read-only; open Studio from a plain terminal or relaunch LooptenderMenu from Finder"
}

func studioInTerminal(e env, name string, o panelOptions, key string, input io.Reader) int {
	ln, err := dockListen(0)
	if err != nil {
		e.errf("%s: cannot listen on 127.0.0.1", name)
		return exitFailed
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	state, err := newPanelState(port, o.idle, time.Now)
	if err != nil {
		e.errf("%s: no random source for the opening address", name)
		return exitFailed
	}
	state.filesServed = o.studioDir != ""
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	reader := &dockReader{ctx: ctx, directory: o.registry, refresh: o.refresh, staleAfter: o.staleAfter, query: inspectDaemon, versions: true, accountsDir: panelAccountsDir, askBB: !o.offline, routerOffline: o.offline}
	if o.offline {
		reader.query = func(ctx context.Context, dir, current string, _ bool) daemonStatus {
			return inspectDaemon(ctx, dir, current, true)
		}
	}
	secret, err := panelRandom(32)
	if err != nil {
		e.errf("%s: no random source for Studio's sessions", name)
		return exitFailed
	}
	terminal := &studioTerminal{secret: []byte(secret), caller: studioTerminalCaller(os.LookupEnv, studioTerminalAncestors), filesServed: state.filesServed}
	person := terminal.caller == "" && !terminal.filesServed
	handler := &panelHandler{state: state, guard: newDockGuard(port), page: newDockServer(port, state, reader), terminal: terminal}
	if handler.studio, err = newStudioAPI(reader, o.refresh, o.studioDir); err != nil {
		e.errf("%s: --studio-dir could not be opened", name)
		return exitFailed
	}
	defer handler.studio.close()
	handler.studio.mount(handler)
	if person {
		handler.studio.ask = newStudioAsk(handler.studio, reader.accountsDir, panelClientsDir(""), reader.clock)
	}
	if a := handler.studio.ask; a != nil {
		a.svc.WithoutProposals()
		defer a.svc.Close()
		defer context.AfterFunc(ctx, a.svc.Close)()
	}
	folder, err := owneronly.Folder("lt-studio-")
	if err != nil {
		e.errf("%s: no private folder for the page that opens Studio", name)
		return exitFailed
	}
	state.dir = folder
	defer owneronly.Remove(folder)
	why := "No browser was started, because --no-open was given. "
	opened := false
	if !o.noOpen {
		if err := studioTerminalOpen(ctx, state, terminal, key, person); err != nil {
			why = fmt.Sprintf("No browser was started: %v. ", err)
		} else {
			opened = true
		}
	}
	running := fmt.Sprintf("Press Ctrl-C to stop Studio. It also stops by itself %s after the last page stops reading from it. Supervision is not affected.", o.idle)
	if opened {
		fmt.Fprintf(e.stdout, "Looptender Studio is running in this terminal, read-only apart from Ask, for this computer only. Its page was sent to your default browser. If no page opened, press Enter for an address to open yourself.\n%s\n", running)
	} else {
		address, _, err := state.mintFor(key, false, person)
		if err != nil {
			e.errf("%s: %v", name, err)
			return exitFailed
		}
		fmt.Fprintf(e.stdout, "Looptender Studio is running in this terminal, read-only apart from Ask, for this computer only. %sOpen this address in a browser on this computer within 30 seconds. It works once:\n\n  %s\n\nAnyone who can read this terminal can use it during those 30 seconds. Press Enter for a new one.\n%s\n", why, address, running)
	}
	go studioTerminalAddresses(ctx, e.stdout, state, key, person, input)
	idle := make(chan struct{})
	go func() {
		tick := time.NewTicker(min(max(o.idle/4, 20*time.Millisecond), 5*time.Second))
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if state.idleRemaining() <= 0 {
					close(idle)
					cancel()
					return
				}
			}
		}
	}()
	stopUsage := startAccountUsageScheduler(ctx, reader.accountsDir, o.offline)
	defer stopUsage()
	code := dockServeHandler(ctx, ln, handler, io.Discard)
	select {
	case <-idle:
		fmt.Fprintf(e.stdout, "Studio stopped after %s without use. Supervision is not affected.\n", o.idle)
	default:
		if code != exitOK {
			e.errf("%s: Studio stopped being served unexpectedly", name)
		}
	}
	return code
}

func studioTerminalOpen(ctx context.Context, state *panelState, terminal *studioTerminal, key string, person bool) error {
	if terminal.caller != "" {
		return fmt.Errorf("this command was started from %s", terminal.caller)
	}
	browser, err := panelBrowser(ctx)
	if err != nil {
		return err
	}
	_, file, err := state.mintFor(key, true, person)
	if err != nil {
		return err
	}
	argv := browser(filepath.Join(state.dir, file))
	cmd := exec.Command(argv[0], argv[1:]...)
	winbatch.Quote(cmd)
	if err := cmd.Start(); err != nil {
		state.removeLaunchPages()
		return errors.New("the default web browser did not start")
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func studioTerminalAddresses(ctx context.Context, out io.Writer, state *panelState, key string, person bool, input io.Reader) {
	if input == nil {
		return
	}
	lines := bufio.NewScanner(input)
	for lines.Scan() {
		if ctx.Err() != nil {
			return
		}
		state.touch()
		address, _, err := state.mintFor(key, false, person)
		if err != nil {
			fmt.Fprintf(out, "No new address: %v.\n", err)
			continue
		}
		fmt.Fprintf(out, "\n  %s\n\n", address)
	}
}
