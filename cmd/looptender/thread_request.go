package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/state"
)

const (
	requestOrigin        = "bb_plugin"
	requestToolOrigin    = "bb_plugin_tool"
	threadRequestUsage   = "usage: looptender complete|await-user --request --via bb-plugin|bb-plugin-tool [--note-stdin] [-c looptender.yaml]"
	threadRequestCaller  = "BB_THREAD_ID does not name a BB thread, so nothing says which thread asks"
	threadRequestLane    = "it comes from a Looptender lane, not from the loop's own thread"
	threadRequestArchive = "the loop is archived"
	completionThread     = completionRefusal("it does not come from the BB thread the loop runs in now")
	completionOwner      = completionRefusal("the loop's owner changed after it was requested")
	completionOwnerBad   = completionRefusal("the loop's owner record could not be read")
)

var requestNoteStdin io.Reader = os.Stdin

func awaitRequestedOperation(op string) bool {
	return requestedOperation(op, opAwaitRequested)
}

func completionRequestedOperation(op string) bool {
	return requestedOperation(op, opCompletionRequested)
}

func requestedOperation(op, requested string) bool {
	return op == requested || op == requestOrigin+"_"+requested || op == requestToolOrigin+"_"+requested
}

func requestViaOf(op string) string {
	switch viaOfOperation(op) {
	case requestOrigin:
		return nativelane.ViaBBPlugin
	case requestToolOrigin:
		return nativelane.ViaBBPluginTool
	}
	return ""
}

func requestOriginOf(via string) string {
	switch via {
	case nativelane.ViaBBPlugin:
		return requestOrigin
	case nativelane.ViaBBPluginTool:
		return requestToolOrigin
	}
	return ""
}

func requestCallerText(via, thread string) string {
	if via == nativelane.ViaBBPluginTool {
		if thread == "" {
			return "asked, as the request says, through the BB plugin's tool, where BB supplies the thread; looptender did not check that"
		}
		return "asked, as the request says, through the BB plugin's tool as thread " + thread + ", where BB supplies the thread; looptender did not check that"
	}
	if thread == "" {
		return "asked through the BB plugin as a thread BB does not confirm"
	}
	return "asked through the BB plugin as thread " + thread + ", which BB does not confirm"
}

func requestCallerFacts(via, thread string) map[string]any {
	if via == "" {
		return nil
	}
	return map[string]any{"via": via, "thread": thread, "callerConfirmed": false}
}

func routeThread(cfg *config.Config, f control.File) (string, bool) {
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		return "", false
	}
	a := cfg.Loop.Agent
	primary := st.Target() == state.Primary
	if !primary {
		c, ok := effectiveRoutes(cfg, st).Find(st.Target())
		if !ok || c.Disabled {
			return "", false
		}
		if a, ok = st.CandidateAgent(c); !ok {
			return "", false
		}
	}
	if a.Adapter != "bb" || a.BB == nil || a.BB.Thread == "" || primary && f.BBTarget != "" && f.BBTarget != a.BB.Thread {
		return "", false
	}
	return a.BB.Thread, true
}

func threadRequestBinding(cfg *config.Config, f control.File) (nativelane.ThreadBinding, error) {
	thread, ok := routeThread(cfg, f)
	if !ok {
		return nativelane.ThreadBinding{}, completionThread
	}
	if control.CheckOwner(f, "", false) != nil {
		return nativelane.ThreadBinding{}, completionOwnerBad
	}
	owner, generation := ownerOf(f)
	return nativelane.ThreadBinding{Thread: thread, OwnerThread: owner, OwnerGeneration: generation}, nil
}

func checkThreadBinding(want, now nativelane.ThreadBinding) error {
	switch {
	case want.Thread != now.Thread:
		return completionThread
	case want != now:
		return completionOwner
	}
	return nil
}

func admitThreadAwait(cfg *config.Config, f control.File, want nativelane.ThreadBinding) error {
	admitted := admitAwaitRequest(cfg.Loop.StateDir, f)
	if admitted != nil && !errors.Is(admitted, errAwaitWaits) {
		return admitted
	}
	now, err := threadRequestBinding(cfg, f)
	if err == nil {
		err = checkThreadBinding(want, now)
	}
	if err != nil {
		return awaitRefusal(err.Error())
	}
	return admitted
}

func threadRequestCommand(e env, cmd string, fs *flag.FlagSet, positional []string, via string, noteStdin bool, load func() (*config.Config, bool)) int {
	allowed := []string{"c", "request", "via", "note-stdin"}
	extra := len(positional) != 0
	fs.Visit(func(f *flag.Flag) { extra = extra || !slices.Contains(allowed, f.Name) })
	if extra || !nativelane.KnownThreadVia(via) {
		e.errf("%s: a request takes no other option, and its note only on standard input; nothing requested. %s", cmd, threadRequestUsage)
		return exitUsage
	}
	refused := func(why error) int {
		e.errf("%s refused, nothing requested: %v", cmd, why)
		return exitFailed
	}
	note := ""
	if noteStdin {
		raw, err := io.ReadAll(io.LimitReader(requestNoteStdin, nativelane.MaxAwaitNote+3))
		if err != nil {
			return refused(errors.New("the note could not be read from standard input"))
		}
		note = strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	}
	cfg, ok := load()
	if !ok {
		return exitUsage
	}
	caller := os.Getenv("BB_THREAD_ID")
	if !transferThreadID.MatchString(caller) {
		return refused(errors.New(threadRequestCaller))
	}
	if os.Getenv(nativelane.EnvLaneID) != "" {
		return refused(errors.New(threadRequestLane))
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil {
		return refused(errors.New("the loop's controls could not be read"))
	}
	if _, archived := archivedNow(cfg.Loop.StateDir); archived {
		return refused(errors.New(threadRequestArchive))
	}
	if cmd == "complete" {
		return requestThreadCompletion(e, cfg, ctl, via, caller, note, refused)
	}
	return requestThreadAwait(e, cfg, ctl, via, caller, note, refused)
}

func requestThreadCompletion(e env, cfg *config.Config, ctl control.File, via, caller, note string, refused func(error) int) int {
	if err := admitCompletionRequest(cfg, ctl); err != nil {
		return refused(err)
	}
	b, err := threadCompletionBinding(cfg, ctl)
	if err != nil {
		return refused(err)
	}
	if b.Thread.Thread != caller {
		return refused(completionThread)
	}
	r, err := nativelane.RequestThreadCompletion(cfg.Loop.StateDir, cfg.Loop.Name, via, note, b, time.Now())
	switch {
	case errors.Is(err, nativelane.ErrCompletionPending):
		e.errf("complete: an earlier completion request is still pending, so nothing new was requested. The loop is not marked complete yet. Check looptender status for this loop.")
		return exitFailed
	case err != nil:
		return refused(threadRequestWriteError(err))
	}
	fmt.Fprintf(e.stdout, "%s: completion requested, not recorded yet. %s Until then the loop is not complete. Check looptender status for this loop before relying on it. The request expires at %s.\n",
		cfg.Loop.Name, threadRequestWhen(e, cfg, "The loop's supervisor records it at its next check, unless a hold, a control change or a changed goal comes first."), r.ExpiresAt().Format(time.RFC3339))
	return exitOK
}

func requestThreadAwait(e env, cfg *config.Config, ctl control.File, via, caller, note string, refused func(error) int) int {
	b, err := threadRequestBinding(cfg, ctl)
	if err != nil {
		return refused(err)
	}
	if b.Thread != caller {
		return refused(completionThread)
	}
	admitted := admitAwaitRequest(cfg.Loop.StateDir, ctl)
	if admitted != nil && !errors.Is(admitted, errAwaitWaits) {
		return refused(admitted)
	}
	if err := checkAwaitAssignmentFor(cfg, ctl, caller); err != nil {
		return refused(err)
	}
	r, err := nativelane.RequestThreadAwait(cfg.Loop.StateDir, cfg.Loop.Name, via, note, b, time.Now())
	switch {
	case errors.Is(err, nativelane.ErrAwaitPending):
		e.errf("await-user: an earlier request is still pending, so nothing new was requested. The hold is not set yet. Check looptender status for this loop.")
		return exitFailed
	case err != nil:
		return refused(threadRequestWriteError(err))
	}
	when := "The loop's supervisor sets it at its next check."
	if admitted != nil {
		when = "The loop is " + ctl.Summary() + ", so the request waits until that ends."
	}
	fmt.Fprintf(e.stdout, "%s: hold requested, not set yet. %s Until then nothing holds the loop for this question. Check looptender status for this loop before relying on the hold. The request expires at %s.\n",
		cfg.Loop.Name, threadRequestWhen(e, cfg, when), r.ExpiresAt().Format(time.RFC3339))
	return exitOK
}

func threadRequestWriteError(err error) error {
	if errors.Is(err, nativelane.ErrAwaitNote) {
		return err
	}
	for _, known := range []error{nativelane.ErrFolderRecord, nativelane.ErrFolderReserved, nativelane.ErrFolderNotOwn, nativelane.ErrFolderUnread} {
		if errors.Is(err, known) {
			return fmt.Errorf("the loop's request folder cannot be used: %w", known)
		}
	}
	return errors.New("the request file could not be written")
}

func threadRequestWhen(e env, cfg *config.Config, when string) string {
	if stopDaemonAnswers(e.ctx, cfg.Loop.StateDir) {
		return when
	}
	return when + " No supervisor answered for this loop, so nothing is recorded until one runs."
}

func requestedByThread(stateDir, operation string, savedAt time.Time) string {
	data, err := awayTail(filepath.Join(stateDir, state.LogName))
	if err != nil {
		return ""
	}
	thread := ""
	lines := bufio.NewScanner(bytes.NewReader(data))
	lines.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for lines.Scan() {
		var ev state.Event
		if json.Unmarshal(lines.Bytes(), &ev) != nil || ev.Event != "control" || ev.Action != operation || ev.At.Before(savedAt) {
			continue
		}
		thread, _ = ev.Extra["thread"].(string)
	}
	if !transferThreadID.MatchString(thread) {
		return ""
	}
	return thread
}
