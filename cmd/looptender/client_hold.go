package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
)

const (
	controlLockIssue = "control_lock_not_a_file"
	outsideSaveIssue = "outside_save_failed"
	controlLockFix   = "Something other than a file is in place of control.lock in the loop's state folder, and looptender could not move it aside. Remove it, then try again: looptender makes a new one."
)

type clientHoldReport struct {
	SchemaVersion  int             `json:"schemaVersion"`
	RegistrationID string          `json:"registrationId"`
	Operation      string          `json:"operation"`
	ControlSave    string          `json:"controlSave"`
	Issues         []string        `json:"issues"`
	Controls       *clientControls `json:"controls,omitempty"`
	Lanes          *clientLanes    `json:"lanes,omitempty"`
	CarriedOut     string          `json:"carriedOut,omitempty"`
	LeftBecause    string          `json:"leftBecause,omitempty"`
	TurnEnded      bool            `json:"turnEnded,omitempty"`
	TurnAsked      bool            `json:"turnAsked,omitempty"`
	Warnings       []string        `json:"warnings,omitempty"`
	stop           stopNowResult
	stopErr        error
	outside        string
	stays          string
	staysShort     string
	expect         string
	notSaved       error
	alsoIn         string
	outsideErr     error
	command        string
}

type clientLanes struct {
	Requested bool            `json:"requested"`
	Result    *state.LaneStop `json:"result,omitempty"`
}

type holdOptions struct {
	Lanes, Now   bool
	DropQueued   bool
	LeaveTurn    bool
	CallerThread string
	AsLimit      string
}

func clientHoldCommand(e env, args []string) int {
	fs := flag.NewFlagSet("client "+args[0], flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	id := fs.String("id", "", "registration ID to hold")
	directory := fs.String("directory", "", "private registry directory")
	asJSON := fs.Bool("json", false, "print versioned save evidence")
	var opts holdOptions
	if args[0] == "stop" {
		fs.BoolVar(&opts.Lanes, "lanes", false, "also stop the lanes: the conversations the supervised one started, and theirs")
		fs.BoolVar(&opts.Now, "immediately", false, "carry the stop out in this command instead of leaving it to the next check")
		fs.BoolVar(&opts.DropQueued, "drop-queued", false, "with --lanes: also delete the messages queued in lanes that have not started or are idle; their text is not kept")
	}
	if err := fs.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("client: invalid hold arguments; see client pause --help or client stop --help")
		return exitUsage
	}
	if fs.NArg() != 0 || !clientRegistrationID.MatchString(*id) || (opts.DropQueued && !opts.Lanes) {
		e.errf("client: provide a registration ID; no positional arguments")
		return exitUsage
	}
	if opts.Now {
		opts.CallerThread = os.Getenv("BB_THREAD_ID")
		if opts.CallerThread != "" && !*asJSON {
			fmt.Fprintf(e.stdout, "this command runs in BB thread %s; if the stop covers it, it is stopped last, and if that ends this command the next check finishes the rest\n", opts.CallerThread)
		}
	}
	r, code := applyClientHoldWith(e.ctx, *directory, *id, args[0], "", "", opts)
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(r) != nil {
			return exitFailed
		}
	} else {
		fmt.Fprintf(e.stdout, "Registration %s: %s control save %s\n", r.RegistrationID, r.Operation, r.ControlSave)
		for _, issue := range r.Issues {
			fmt.Fprintf(e.stdout, "issue: %s\n", issue)
			if issue == controlLockIssue {
				fmt.Fprintln(e.stdout, controlLockFix)
			}
		}
		switch {
		case r.ControlSave == "not_attempted" && (r.TurnAsked || r.TurnEnded):
			fmt.Fprintln(e.stdout, "The stop was not saved. "+turnWithoutControlLine(r.TurnAsked, r.TurnEnded))
		case r.CarriedOut == "now":
			fmt.Fprintln(e.stdout, "Stop carried out in this command.")
			if r.Lanes != nil && r.Lanes.Result != nil {
				fmt.Fprintln(e.stdout, describeLaneStop(*r.Lanes.Result))
			}
		case r.ControlSave == "confirmed" && r.LeftBecause == configChangedReason:
			for _, line := range stopChangedLines(r.Lanes != nil, r.TurnAsked, r.TurnEnded) {
				fmt.Fprintln(e.stdout, line)
			}
		case r.ControlSave == "confirmed" && r.LeftBecause == targetChangedReason:
			fmt.Fprintln(e.stdout, stopTargetLine)
			fmt.Fprintln(e.stdout, stopTargetEndIt)
		case r.ControlSave == "confirmed" && r.LeftBecause != "":
			fmt.Fprintf(e.stdout, "Stop saved and left to the loop's checks: %s.\n", r.LeftBecause)
		case r.ControlSave == "confirmed":
			fmt.Fprintln(e.stdout, "Hold saved; provider action is not confirmed. Inspect status before another action.")
		}
		if r.alsoIn != "" {
			fmt.Fprintf(e.stdout, registeredOnlyText+"\n", r.Operation, r.alsoIn)
		}
		if r.outsideErr != nil {
			fmt.Fprintf(e.stdout, registeredOnlyLost+"\n", r.Operation, r.outsideErr)
		}
		for _, w := range r.Warnings {
			fmt.Fprintf(e.stdout, "warning: %s\n", stopWarningWords(w))
		}
	}
	return code
}

func applyClientHold(ctx context.Context, directory, id, operation string) (clientHoldReport, int) {
	return applyClientHoldFrom(ctx, directory, id, operation, "", "")
}

func applyClientHoldFrom(ctx context.Context, directory, id, operation, origin, expect string) (clientHoldReport, int) {
	return applyClientHoldWith(ctx, directory, id, operation, origin, expect, holdOptions{})
}

func applyClientHoldWith(ctx context.Context, directory, id, operation, origin, expect string, opts holdOptions) (clientHoldReport, int) {
	if operation != "stop" {
		opts = holdOptions{}
	}
	if !opts.Lanes {
		opts.DropQueued = false
	}
	var stopCfg, unusableCfg *config.Config
	r := clientHoldReport{SchemaVersion: 1, RegistrationID: id, Operation: operation, ControlSave: "not_attempted", Issues: []string{}}
	reject := errors.New("client hold rejected")
	fail := func(issue string) error { r.Issues = append(r.Issues, issue); return reject }
	if operation != "pause" && operation != "stop" {
		return r, exitUsage
	}
	dir, err := registryDirectory(directory)
	if err != nil {
		r.Issues = append(r.Issues, "registry_unavailable")
		return r, exitFailed
	}
	var bound registry.Entry
	var boundCfg *config.Config
	err = registry.WithEntry(dir, id, func(entry registry.Entry) error {
		if ctx.Err() != nil {
			return fail("cancelled")
		}
		bound = entry
		cfg, ok := clientHoldConfig(entry)
		if ok {
			boundCfg = cfg
		}
		if !ok {
			if clientHoldWithoutFolder(ctx, entry, &r, opts) {
				return nil
			}
			return fail("binding_unavailable")
		}
		gate := "stop"
		if operation == "pause" {
			gate = "paused"
		}
		if req, local := configuredLocalHold(cfg, gate, entry); local {
			if opts.Now || opts.Lanes || opts.DropQueued || origin != "" || expect != "" || req.check == nil {
				return fail("local_hold_unavailable")
			}
			check := req.check
			req.check = func(o control.LocalOwner) bool {
				current, ok := clientEntry(dir, id)
				return ok && current == entry && entry.StateDir == req.runtime && check(o)
			}
			r.ControlSave = "unconfirmed"
			if _, err := whileControlsAreBusy(func() (control.File, error) { return control.File{}, saveLocalHold(ctx, req, nil) }); err != nil {
				return err
			}
			r.ControlSave = "confirmed"
			if operation == "stop" {
				r.CarriedOut = "saved_only"
			}
			return nil
		}
		var initial control.File
		if readTransferRecord(entry.StateDir, control.FileName, &initial) != nil {
			unusableCfg = cfg
			return fail("control_unavailable")
		}
		f, err := updateHoldFromAnnotated(entry.StateDir, operation, origin, func(f *control.File) error {
			if ctx.Err() != nil {
				return fail("cancelled")
			}
			current, ok := clientEntry(dir, id)
			if !ok || current != entry {
				return fail("registration_changed")
			}
			fresh, ok := clientHoldConfig(entry)
			if !ok || cfg.IsLoaded() && (!fresh.IsLoaded() || cfg.CheckSources() != nil || fresh.CheckSources() != nil) {
				return fail("binding_changed")
			}
			var checked control.File
			if readTransferRecord(entry.StateDir, control.FileName, &checked) != nil || !reflect.DeepEqual(checked, *f) {
				return fail("control_unavailable")
			}
			if expect != "" && !expectDigestMatches(controlDigest(checked), expect) {
				return fail("observation_changed")
			}
			if operation == "pause" {
				f.Paused = true
			} else {
				f.Stop = true
				if opts.Lanes {
					at := time.Now().UTC()
					f.StopLanesAt, f.StopLanesDropQueued = &at, opts.DropQueued
				}
			}
			r.ControlSave = "unconfirmed"
			return nil
		}, nil)
		inPlace := folderInPlace(entry.StateDir)
		if inPlace && (err == nil || errors.Is(err, errControlHistory)) {
			recordRegistration(entry.StateDir, entry.ID)
		}
		if errors.Is(err, snapshot.ErrNotRegular) && controlLockIsNotAFile(entry.StateDir) {
			unusableCfg = cfg
			return fail(controlLockIssue)
		}
		if err != nil && !errors.Is(err, errControlHistory) {
			return err
		}
		r.ControlSave = "confirmed"
		r.Controls = &clientControls{f.Enabled, f.Paused, f.Stop, f.AwaitingUser, f.Completed}
		stopCfg = cfg
		if errors.Is(err, errControlHistory) {
			r.Issues = append(r.Issues, "incident_history_unavailable")
		}
		if !inPlace || state.Append(entry.StateDir, state.Event{Loop: entry.Loop, Event: "control", Action: operation, Reason: f.Summary()}) != nil {
			r.Issues = append(r.Issues, "run_history_unavailable")
		}
		return nil
	})
	if err != nil && clientHoldOutsideControls(ctx, bound, &r, opts, errors.Is(err, reject)) {
		err, stopCfg = nil, boundCfg
		if opts.Now && stopCfg == nil {
			r.Issues = append(r.Issues, "stop_now_failed")
		}
	}
	if err == nil && r.outside == "" && onlyRegistered(boundCfg) {
		add := savedOutside(operation, "", opts.Lanes, opts.DropQueued)
		add.heldLoop = heldLoopIn(bound.ConfigPath, bound.Loop, bound.StateDir)
		if _, r.alsoIn, r.outsideErr = saveHoldForLater(bound.ConfigPath, add); r.outsideErr != nil {
			r.ControlSave, r.alsoIn = "unconfirmed", ""
			r.Issues = append(r.Issues, outsideSaveIssue)
		}
	}
	if err != nil && operation == "stop" && opts.Now && !opts.LeaveTurn && unusableCfg != nil {
		r.TurnAsked, r.TurnEnded = endTurnWithoutControl(ctx, unusableCfg)
	}
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			r.Issues = append(r.Issues, "busy")
			return r, exitSkipped
		}
		if errors.Is(err, errLocalStageCleanup) {
			r.Issues = append(r.Issues, "local_staging_cleanup_unconfirmed")
		}
		if !errors.Is(err, reject) {
			r.Issues = append(r.Issues, "control_or_registration_unavailable")
		}
		return r, exitFailed
	}
	if operation == "stop" && r.CarriedOut == "" {
		r.CarriedOut = "left_to_check"
		if stopCfg != nil {
			if _, changed := configChanged(stopCfg); changed {
				r.LeftBecause = configChangedReason
				if r.ControlSave == "confirmed" && !opts.LeaveTurn {
					now, _ := stopNow(ctx, stopCfg, stopNowWait, opts.CallerThread)
					r.TurnAsked, r.TurnEnded = now.TurnAsked, now.TurnEnded
				}
			}
		}
		if (r.LeftBecause == "" || r.outside == outsideControls) && stopCfg != nil && targetChanged(stopCfg) {
			if r.outside != "" {
				r.outside = outsideTarget
			}
			r.CarriedOut, r.LeftBecause = "saved_only", targetChangedReason
			if opts.Now {
				r.Issues = append(r.Issues, "stop_now_failed")
			}
		}
		if opts.Lanes {
			r.Lanes = &clientLanes{Requested: true}
		}
	}
	if operation == "stop" && opts.Now && stopCfg != nil && r.ControlSave == "confirmed" && r.LeftBecause != configChangedReason && r.LeftBecause != targetChangedReason {
		now, err := stopNow(ctx, stopCfg, stopNowWait, opts.CallerThread)
		r.CarriedOut, r.LeftBecause, r.TurnAsked, r.TurnEnded = now.CarriedOut, now.Why, now.TurnAsked, now.TurnEnded
		r.stop, r.stopErr = now, err
		for _, w := range now.Warnings {
			if c := stopWarningCode(w); !slices.Contains(r.Warnings, c) {
				r.Warnings = append(r.Warnings, c)
			}
		}
		if r.Lanes != nil {
			r.Lanes.Result = now.Lanes
		}
		if now.failed(err) {
			r.Issues = append(r.Issues, "stop_now_failed")
		}
	}
	if len(r.Issues) > 0 {
		return r, exitFailed
	}
	return r, exitOK
}

const controlExpectPrefixTag = "sha256prefix:"

func expectDigestMatches(actual, expect string) bool {
	if expect == "" {
		return true
	}
	if prefix, ok := strings.CutPrefix(expect, controlExpectPrefixTag); ok {
		if len(prefix) != 16 || len(actual) < 16 {
			return false
		}
		for i := 0; i < len(prefix); i++ {
			c := prefix[i]
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
				return false
			}
		}
		return strings.HasPrefix(actual, prefix)
	}
	return actual == expect
}
