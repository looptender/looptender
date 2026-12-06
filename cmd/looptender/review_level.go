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

// A loop's review level (review-level.json) says how its review lanes treat
// Low and nit findings: light lists them for follow-up, standard blocks on
// Low findings until each is fixed or answered, thorough blocks on both.
// The wake carries one fixed line for it; looptender never reads a review,
// checks a finding or merges. No level waives the independent review, green
// checks, or a security, privacy or higher finding.
//
// Raising the level, or setting the same one, is open to whoever may name
// the decisions record. Lowering it, clear from thorough included, is a
// person's alone, from an ordinary terminal outside BB.

const reviewLevelUsage = "usage: looptender review-level set light|standard|thorough | clear | show [-c looptender.yaml] [--json]"

var errReviewLevelLowerNotPerson = errors.New("lowering the review level is a person's action: run it from an ordinary terminal outside BB, with no supervised-loop marker")

// reviewLevelChain reads this process and its ancestors for the person
// check; tests replace it with a fixed process table.
var reviewLevelChain peerProcess = systemPeerProcess{}

// reviewLevelByPerson is the person evidence for lowering: no BB thread
// identity or supervisor marker in this process's environment
// (enrollByPerson), nor in any same-user ancestor (peerChainAgent, the
// panel's check), so an agent that unsets its own variables is still seen.
// A chain that cannot be read counts as an agent's: on a system where it
// cannot be read at all, lowering is refused. Cooperative evidence, not
// authentication.
func reviewLevelByPerson() bool {
	return enrollByPerson() && !peerChainAgent(reviewLevelChain, os.Getpid(), os.Getuid())
}

// reviewLevelChange is one requested change, judged by decideReviewLevelChange.
type reviewLevelChange struct {
	From, To control.ReviewLevel
	// Person is reviewLevelByPerson: cooperative evidence, not
	// authentication.
	Person bool
	// Caller is the decisions record's caller check for anyone else.
	Caller error
}

// decideReviewLevelChange is the pure decision on a change: lowering needs
// a person; anything else needs a caller who may name the decisions record.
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

// reviewLevelView is what status, show and the panel carry.
type reviewLevelView struct {
	// Level is light, standard or thorough: standard when no record exists
	// or it cannot be read.
	Level string `json:"level"`
	// Set says a record names the level; By and SetAt are from it.
	Set   bool       `json:"set"`
	By    string     `json:"by,omitempty"`
	SetAt *time.Time `json:"setAt,omitempty"`
	// Unreadable is set when a record exists and cannot be read.
	Unreadable bool `json:"unreadable,omitempty"`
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

// reviewLevelLine is the status line.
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
	// An unreadable record counts as thorough here, so replacing or clearing
	// it is a person's: an agent cannot lower a level it cannot see.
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
