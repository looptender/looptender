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

// A loop's successor thread is a declaration of where its work went: the
// conversation that owns the loop, or a person, names the BB thread the work
// continues in, so a person looking at that thread can be offered to
// continue the loop there. It moves, resumes, archives and creates nothing,
// grants the named thread no authority, and is never inferred from a prompt,
// a title or a note. A person can clear or replace it.

// successorRequest is everything the decision needs, read under the loop's
// control lock.
type successorRequest struct {
	Caller string // BB_THREAD_ID; "" outside BB
	// Supervised is the supervisor marker (LOOPTENDER_SUPERVISED_LOOP) of a
	// process with no BB_THREAD_ID: "" for none, "this" when it names this
	// loop (its own headless session), "other" when it names another loop.
	Supervised string
	Owner      string // the loop's recorded owner thread; "" when it has none
	OwnerErr   error  // control.CheckOwner for the caller
	LoopThread string // the loop's configured BB thread
	Thread     string // the thread to declare; "" when clearing
	Clear      bool
	Current    string // the thread declared now; "" when none
}

// Outcomes of a successor request.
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

// decideSuccessor is the pure decision: what a request does, or why it is refused.
func decideSuccessor(r successorRequest) (string, error) {
	if !r.Clear && !transferThreadID.MatchString(r.Thread) {
		return "", errSuccessorThread
	}
	if !r.Clear && r.Thread == r.LoopThread {
		return "", errSuccessorSelf
	}
	// A session another loop's supervisor started is not a person.
	if r.Caller == "" && r.Supervised == "other" {
		return "", errSuccessorNotOwner
	}
	if r.Caller != "" {
		if r.OwnerErr != nil {
			return "", fmt.Errorf("%w (%v)", errSuccessorNotOwner, r.OwnerErr)
		}
		// With no recorded owner, the loop's own thread stands for it.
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
	// Ownership is judged, and the declaration written, under the control
	// lock every ownership change takes, so a thread that has just lost the
	// loop cannot still write it. The lock is not waited for.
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
		req.Current = "unreadable" // an unreadable declaration is cleared like any other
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

// successorThreadView is the declaration as status shows it. Superseded
// says why a later, real move makes it stale; Unavailable says why the
// record could not be read (then Thread is empty and nothing is declared).
type successorThreadView struct {
	Thread      string    `json:"thread,omitempty"`
	By          string    `json:"by,omitempty"`
	DeclaredAt  time.Time `json:"declaredAt,omitzero"`
	Superseded  string    `json:"superseded,omitempty"`
	Unavailable string    `json:"unavailable,omitempty"`
}

// successorThreadOf is the loop's declaration, nil when there is none. A
// declaration a later succession, supersession or move has overtaken is
// shown with why, so status never presents it as current; an unreadable
// record is shown as unavailable, and declares nothing.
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

// successorOvertaken is why a declaration no longer says where the work is,
// or "" while it does.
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
