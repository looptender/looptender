package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"time"
)

const (
	studioTerminalRefusal   = "refused: Studio is read-only on Windows. Use looptender commands in a terminal to change something, for example looptender pause or looptender stop."
	studioTerminalNoAsk     = "Ask is not available in Studio on Windows yet"
	studioTerminalNoChanges = "--allow-changes is not available on Windows yet, where Studio is read-only, so nothing was started. Use looptender commands in a terminal to change something."
	studioTerminalNoClassic = "--classic: Studio does not serve the old panel page, so nothing was opened. looptender dock serves it on Windows, read-only."
	studioTerminalNoProcess = "on Windows, Studio runs in the terminal that started it and has no background process. Press Ctrl-C in that terminal to stop it."
	studioTerminalNoPanel   = "--panel-directory has no use on Windows, where Studio has no background process."
)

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
	handler := &panelHandler{state: state, guard: newDockGuard(port), page: newDockServer(port, state, reader), terminal: true}
	if handler.studio, err = newStudioAPI(reader, o.refresh, o.studioDir); err != nil {
		e.errf("%s: --studio-dir could not be opened", name)
		return exitFailed
	}
	defer handler.studio.close()
	handler.studio.mount(handler)
	address, _, err := state.mint(key, false)
	if err != nil {
		e.errf("%s: %v", name, err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "Looptender Studio is running in this terminal, read-only, for this computer only. Open this address in a browser on this computer within 30 seconds. It works once:\n\n  %s\n\nAnyone who can read this terminal can use it during those 30 seconds. Press Enter for a new one.\nPress Ctrl-C to stop Studio. It also stops by itself %s after the last page stops reading from it. Supervision is not affected.\n", address, o.idle)
	go studioTerminalAddresses(ctx, e.stdout, state, key, input)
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

func studioTerminalAddresses(ctx context.Context, out io.Writer, state *panelState, key string, input io.Reader) {
	if input == nil {
		return
	}
	lines := bufio.NewScanner(input)
	for lines.Scan() {
		if ctx.Err() != nil {
			return
		}
		state.touch()
		address, _, err := state.mint(key, false)
		if err != nil {
			fmt.Fprintf(out, "No new address: %v.\n", err)
			continue
		}
		fmt.Fprintf(out, "\n  %s\n\n", address)
	}
}
