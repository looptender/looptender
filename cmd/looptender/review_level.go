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
	"github.com/looptender/looptender/internal/prompt"
)

const reviewLevelUsage = "usage: looptender review-level set light|standard|thorough | clear | show [-c looptender.yaml] [--json]"

var errReviewLevelLowerNotPerson = errors.New("lowering the review level is a person's action: run it from an ordinary terminal outside BB, with no supervised-loop marker")

var reviewLevelChain peerProcess = systemPeerProcess{}

func reviewLevelByPerson() bool {
	return enrollByPerson() && !peerChainAgent(reviewLevelChain, os.Getpid(), os.Getuid())
}

type reviewLevelChange struct {
	From, To control.ReviewLevel
	Person   bool
	Caller   error
}

func decideReviewLevelChange(c reviewLevelChange) error {
	if control.ReviewLevelLowers(c.From, c.To) && !c.Person {
		return errReviewLevelLowerNotPerson
	}
	if c.Person {
		return nil
	}
	if c.Caller != nil {
		return fmt.Errorf("only the thread that owns the loop, or a person from an ordinary terminal outside BB, can change its review level (%v)", c.Caller)
	}
	return nil
}

type reviewLevelView struct {
	Level      string     `json:"level"`
	Set        bool       `json:"set"`
	By         string     `json:"by,omitempty"`
	SetAt      *time.Time `json:"setAt,omitempty"`
	Unreadable bool       `json:"unreadable,omitempty"`
}

func reviewLevelOf(stateDir string) reviewLevelView {
	r, err := control.LoadReviewLevel(stateDir)
	switch {
	case err != nil:
		return reviewLevelView{Level: string(control.ReviewStandard), Unreadable: true}
	case r == nil:
		return reviewLevelView{Level: string(control.ReviewStandard)}
	}
	at := r.SetAt
	return reviewLevelView{Level: string(r.Level), Set: true, By: r.By, SetAt: &at}
}

func reviewLevelLine(v reviewLevelView) string {
	switch {
	case v.Unreadable:
		return "review level: standard (" + control.ReviewLevelFileName + " could not be read; set it again or clear it)"
	case !v.Set:
		return "review level: standard (default)"
	}
	return fmt.Sprintf("review level: %s (set %s by %s)", v.Level, v.SetAt.UTC().Format(time.RFC3339), v.By)
}

func reviewLevelCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf("%s", reviewLevelUsage)
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	var to control.ReviewLevel
	switch sub {
	case "set":
		if len(rest) == 0 {
			e.errf("%s", reviewLevelUsage)
			return exitUsage
		}
		l, ok := control.ParseReviewLevel(rest[0])
		if !ok {
			e.errf("review-level set: the level must be light, standard or thorough")
			return exitUsage
		}
		to, rest = l, rest[1:]
	case "clear":
		to = control.ReviewStandard
	case "show":
	default:
		e.errf("review-level: unknown subcommand; use set, clear or show")
		return exitUsage
	}
	fs := flag.NewFlagSet("review-level "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfgPath := fs.String("c", "", configFlagHelp("loop configuration path"))
	asJSON := fs.Bool("json", false, "machine-readable result")
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("review-level %s: invalid arguments; see review-level %s --help", sub, sub)
		return exitUsage
	}
	if fs.NArg() != 0 {
		e.errf("%s", reviewLevelUsage)
		return exitUsage
	}
	if !configDefault(e, "review-level", fs, cfgPath) {
		return exitUsage
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		e.errf("review-level: configuration unavailable; inspect it privately")
		return exitUsage
	}
	dir := cfg.Loop.StateDir
	if sub == "show" {
		v := reviewLevelOf(dir)
		if *asJSON {
			if json.NewEncoder(e.stdout).Encode(struct {
				ReviewLevel reviewLevelView `json:"reviewLevel"`
			}{v}) != nil {
				return exitFailed
			}
			return exitOK
		}
		fmt.Fprintln(e.stdout, reviewLevelLine(v))
		return exitOK
	}
	held, err := lock.AcquireNamed(dir, lock.Control)
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			e.errf("review-level: the loop's control record is being changed; nothing written, try again")
			return exitSkipped
		}
		e.errf("review-level: the control lock could not be taken; nothing written")
		return exitFailed
	}
	defer held.Release()
	ctl, err := control.Load(dir)
	if err != nil {
		e.errf("review-level: the control record could not be read; nothing written")
		return exitFailed
	}
	from := control.ReviewStandard
	current, loadErr := control.LoadReviewLevel(dir)
	switch {
	case loadErr != nil:
		from = control.ReviewThorough
	case current != nil:
		from = current.Level
	}
	c := decisionsCaller{Caller: os.Getenv("BB_THREAD_ID"), OwnerErr: control.CheckOwner(ctl, os.Getenv("BB_THREAD_ID"), false), LoopThread: bbThreadOf(cfg)}
	if c.Caller == "" && os.Getenv(control.SupervisedLoopVar) != "" {
		c.Supervised = "other"
		if supervisedBy(dir) {
			c.Supervised = "this"
		}
	}
	if ctl.Ownership != nil {
		c.Owner = ctl.Ownership.ThreadID
	}
	if err := decideReviewLevelChange(reviewLevelChange{From: from, To: to, Person: reviewLevelByPerson(), Caller: decideDecisionsCaller(c)}); err != nil {
		e.errf("review-level %s refused, nothing written: %v", sub, err)
		return exitFailed
	}
	outcome := "set"
	if sub == "clear" {
		outcome = "cleared"
		if current == nil && loadErr == nil {
			outcome = "none"
		} else if err := control.ClearReviewLevel(dir); err != nil {
			e.errf("review-level clear: the record could not be removed: %v", err)
			return exitFailed
		}
	} else if err := control.SaveReviewLevel(dir, control.ReviewLevelRecord{Level: to, By: c.by(), SetAt: time.Now().UTC()}); err != nil {
		e.errf("review-level set: the record could not be saved: %v", err)
		return exitFailed
	}
	v := reviewLevelOf(dir)
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(struct {
			Outcome     string          `json:"outcome"`
			ReviewLevel reviewLevelView `json:"reviewLevel"`
		}{outcome, v}) != nil {
			return exitFailed
		}
		return exitOK
	}
	switch outcome {
	case "none":
		fmt.Fprintf(e.stdout, "Loop %s has no review level record; it reviews at standard. Nothing changed.\n", cfg.Loop.Name)
	case "cleared":
		fmt.Fprintf(e.stdout, "Loop %s reviews at standard again.\n", cfg.Loop.Name)
	default:
		fmt.Fprintf(e.stdout, "Loop %s reviews at %s. Full wakes carry this line:\n%s", cfg.Loop.Name, to, prompt.ReviewLevelLine(to))
	}
	return exitOK
}
