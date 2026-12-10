package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
)

type successorRequest struct {
	Caller     string
	Supervised string
	Owner      string
	OwnerErr   error
	LoopThread string
	Thread     string
	Clear      bool
	Current    string
}

const (
	successorDeclared  = "declared"
	successorReplaced  = "replaced"
	successorUnchanged = "unchanged"
	successorCleared   = "cleared"
	successorNone      = "none"
)

var (
	errSuccessorNotOwner = errors.New("only the thread that owns the loop, or a person from an ordinary terminal outside BB, can declare or clear its successor thread")
	errSuccessorSelf     = errors.New("a loop's own thread cannot be its successor thread")
	errSuccessorThread   = errors.New("--thread must be a BB thread ID (thr_…)")
)

func decideSuccessor(r successorRequest) (string, error) {
	if !r.Clear && !transferThreadID.MatchString(r.Thread) {
		return "", errSuccessorThread
	}
	if !r.Clear && r.Thread == r.LoopThread {
		return "", errSuccessorSelf
	}
	if r.Caller == "" && r.Supervised == "other" {
		return "", errSuccessorNotOwner
	}
	if r.Caller != "" {
		if r.OwnerErr != nil {
			return "", fmt.Errorf("%w (%v)", errSuccessorNotOwner, r.OwnerErr)
		}
		if r.Owner == "" && r.Caller != r.LoopThread {
			return "", errSuccessorNotOwner
		}
	}
	switch {
	case r.Clear && r.Current == "":
		return successorNone, nil
	case r.Clear:
		return successorCleared, nil
	case r.Current == r.Thread:
		return successorUnchanged, nil
	case r.Current != "":
		return successorReplaced, nil
	}
	return successorDeclared, nil
}

func successorCommand(e env, args []string) int {
	fs := flag.NewFlagSet("successor", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	path := fs.String("c", "", configFlagHelp("loop configuration path"))
	thread := fs.String("thread", "", "the BB thread where this loop's work continues (a declaration only)")
	clear := fs.Bool("clear", false, "remove the declaration")
	asJSON := fs.Bool("json", false, "machine-readable result")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("successor: invalid arguments; see successor --help")
		return exitUsage
	}
	if fs.NArg() != 0 || *clear == (*thread != "") {
		e.errf("usage: looptender successor --thread THREAD_ID | --clear [-c looptender.yaml] [--json]")
		return exitUsage
	}
	if !configDefault(e, "successor", fs, path) {
		return exitUsage
	}
	cfg, err := config.Load(*path)
	if err != nil {
		e.errf("successor: configuration unavailable; inspect it privately")
		return exitUsage
	}
	dir := cfg.Loop.StateDir
	held, err := lock.AcquireNamed(dir, lock.Control)
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			e.errf("successor: the loop's control record is being changed; nothing written, try again")
			return exitSkipped
		}
		e.errf("successor: the control lock could not be taken; nothing written")
		return exitFailed
	}
	defer held.Release()
	ctl, err := control.Load(dir)
	if err != nil {
		e.errf("successor: the control record could not be read; nothing written")
		return exitFailed
	}
	current, err := control.LoadSuccessorThread(dir)
	if err != nil && !*clear {
		e.errf("successor: %v; clear it with --clear first, nothing written", err)
		return exitFailed
	}
	req := successorRequest{Caller: os.Getenv("BB_THREAD_ID"), OwnerErr: control.CheckOwner(ctl, os.Getenv("BB_THREAD_ID"), false), LoopThread: bbThreadOf(cfg), Thread: *thread, Clear: *clear}
	if req.Caller == "" && os.Getenv(control.SupervisedLoopVar) != "" {
		req.Supervised = "other"
		if supervisedBy(dir) {
			req.Supervised = "this"
		}
	}
	if ctl.Ownership != nil {
		req.Owner = ctl.Ownership.ThreadID
	}
	if current != nil {
		req.Current = current.Thread
	} else if err != nil {
		req.Current = "unreadable"
	}
	outcome, err := decideSuccessor(req)
	if err != nil {
		e.errf("successor refused, nothing written: %v", err)
		if errors.Is(err, errSuccessorThread) {
			return exitUsage
		}
		return exitFailed
	}
	switch outcome {
	case successorDeclared, successorReplaced:
		by := "person"
		switch {
		case req.Caller != "":
			by = req.Caller
		case req.Supervised == "this":
			by = "supervised session"
		}
		err = control.SaveSuccessorThread(dir, control.SuccessorThread{Thread: *thread, By: by, DeclaredAt: time.Now().UTC()})
	case successorCleared:
		err = control.ClearSuccessorThread(dir)
	}
	if err != nil {
		e.errf("successor: the declaration could not be saved: %v", err)
		return exitFailed
	}
	if *asJSON {
		v := struct {
			Outcome         string `json:"outcome"`
			SuccessorThread string `json:"successorThread,omitempty"`
		}{Outcome: outcome, SuccessorThread: *thread}
		if json.NewEncoder(e.stdout).Encode(v) != nil {
			return exitFailed
		}
		if outcome == successorDeclared || outcome == successorReplaced {
			printDecisionsNotice(e, cfg, "a successor thread was declared")
		}
		return exitOK
	}
	switch outcome {
	case successorNone:
		fmt.Fprintf(e.stdout, "Loop %s declares no successor thread; nothing changed.\n", cfg.Loop.Name)
	case successorCleared:
		fmt.Fprintf(e.stdout, "Loop %s no longer declares a successor thread.\n", cfg.Loop.Name)
	case successorUnchanged:
		fmt.Fprintf(e.stdout, "Loop %s already declares %s as its successor thread; nothing changed.\n", cfg.Loop.Name, *thread)
	default:
		fmt.Fprintf(e.stdout, "Loop %s declares %s as its successor thread, where its work continues.\n", cfg.Loop.Name, *thread)
	}
	fmt.Fprintln(e.stdout, "This is a declaration only: nothing was moved, resumed, archived or created, and the loop's holds are unchanged.")
	if outcome == successorDeclared || outcome == successorReplaced {
		printDecisionsNotice(e, cfg, "a successor thread was declared")
	}
	return exitOK
}

type successorThreadView struct {
	Thread      string    `json:"thread,omitempty"`
	By          string    `json:"by,omitempty"`
	DeclaredAt  time.Time `json:"declaredAt,omitzero"`
	Superseded  string    `json:"superseded,omitempty"`
	Unavailable string    `json:"unavailable,omitempty"`
}

func successorThreadOf(stateDir string, ctl control.File, archived *archiveView, boundThreads ...string) *successorThreadView {
	s, err := control.LoadSuccessorThread(stateDir)
	if err != nil {
		return &successorThreadView{Unavailable: control.SuccessorThreadFileName + " could not be read; clear it with looptender successor --clear"}
	}
	if s == nil {
		return nil
	}
	v := &successorThreadView{Thread: s.Thread, By: s.By, DeclaredAt: s.DeclaredAt, Superseded: successorOvertaken(stateDir, s.Thread, ctl, archived, boundThreads)}
	return v
}

func successorOvertaken(stateDir, thread string, ctl control.File, archived *archiveView, boundThreads []string) string {
	switch {
	case ctl.SupersededBy != "":
		return "the loop was superseded"
	case archived != nil && archived.ContinuedIn != nil:
		return "the loop is continued in loop " + archived.ContinuedIn.Loop
	case control.LoadSucceededBy(stateDir) != nil:
		return "a successor loop has been declared for this loop"
	}
	for _, b := range boundThreads {
		if b != "" && b == thread {
			return "the loop now supervises that thread"
		}
	}
	return ""
}
