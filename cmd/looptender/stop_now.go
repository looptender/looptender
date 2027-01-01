package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

const stopNowWait = 5 * time.Second

type stopNowResult struct {
	CarriedOut string          `json:"carriedOut"`
	Why        string          `json:"why,omitempty"`
	Action     string          `json:"action,omitempty"`
	Reason     string          `json:"reason,omitempty"`
	Recorded   bool            `json:"recorded,omitempty"`
	Lanes      *state.LaneStop `json:"lanes,omitempty"`
	Warnings   []string        `json:"warnings,omitempty"`
	TurnEnded  bool            `json:"turnEnded,omitempty"`
	TurnAsked  bool            `json:"turnAsked,omitempty"`
}

func (r stopNowResult) failed(err error) bool {
	switch {
	case r.CarriedOut == "now":
		return err != nil && !r.Recorded
	case r.Why == "check_running", r.Why == "session_claimed", r.Why == "bb_not_found", r.Why == configChangedReason:
		return false
	}
	return true
}

func endedFromRecord() stopNowResult {
	return stopNowResult{CarriedOut: "now", Action: "stop", Reason: "stop requested", TurnAsked: true, TurnEnded: true}
}

func stopNow(ctx context.Context, cfg *config.Config, wait time.Duration, caller string) (stopNowResult, error) {
	r := stopNowResult{CarriedOut: "left_to_check"}
	if record, changed := configChanged(cfg); changed {
		r.Why = configChangedReason
		if r.TurnAsked, r.TurnEnded = endRecordedTurn(ctx, cfg); r.TurnEnded {
			return r, nil
		}
		return r, errors.New(record.note())
	}
	if targetChanged(cfg) {
		r.CarriedOut, r.Why = "saved_only", targetChangedReason
		return r, errTargetChanged
	}
	deadline := time.Now().Add(wait)
	var l *lock.Lock
	for {
		var err error
		l, err = lock.Acquire(cfg.Loop.StateDir)
		if err == nil {
			break
		}
		if !errors.Is(err, lock.ErrHeld) {
			r.Why = "lock_unavailable"
			r.TurnAsked, r.TurnEnded = endNotedTurn(ctx, cfg.Loop.StateDir)
			return r, err
		}
		if ctx.Err() != nil {
			r.Why = "cancelled"
			return r, ctx.Err()
		}
		if time.Now().After(deadline) {
			r.Why = "check_running"
			return r, nil
		}
		select {
		case <-ctx.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
	defer l.Release()
	if err := checkTransferSources(cfg, true); err != nil {
		r.Why = "sources_changed"
		if _, changed := configFileChanged(cfg.Path()); changed {
			r.Why = configChangedReason
		}
		asked, ended := endStoppedTurn(ctx, cfg)
		if ended && r.Why != configChangedReason {
			return endedFromRecord(), nil
		}
		r.TurnAsked, r.TurnEnded = asked, ended
		return r, err
	}
	if !supervise.StopReachable(cfg) {
		r.Why = "bb_not_found"
		return r, nil
	}
	var rep report.Reporter = report.Nop{}
	if cfg.Loop.Report != nil {
		w, err := report.NewRecorded(*cfg.Loop.Report, cfg.Loop.StateDir)
		if err != nil {
			r.Warnings = append(r.Warnings, fmt.Sprintf("reports disabled: %v", err))
		}
		rep = w
	}
	opts := supervise.Options{Version: version, Reporter: rep, StopOnly: true, CallerThread: caller, SavedHold: savedHoldForAStop(cfg)}
	if deadline, ok := ctx.Deadline(); ok {
		opts.Deadline = deadline.Add(-2 * time.Second)
	}
	res, err := supervise.Tick(ctx, cfg, opts)
	r.Warnings = append(r.Warnings, res.Warnings...)
	var claimed *session.ClaimedError
	if errors.As(err, &claimed) {
		r.Why = "session_claimed"
		return r, err
	}
	if err != nil && !res.Recorded {
		if _, done := endStoppedTurn(ctx, cfg); done {
			ended := endedFromRecord()
			ended.Warnings = r.Warnings
			return ended, nil
		}
	}
	r.CarriedOut, r.Action, r.Reason, r.Recorded, r.Lanes = "now", res.Action, res.Reason, res.Recorded, res.LaneStop
	if res.State == string(decide.Unknown) {
		r.TurnAsked, r.TurnEnded = endNotedTurn(ctx, cfg.Loop.StateDir)
	}
	return r, err
}

func stopCmd(e env, cfg *config.Config, note string, lanes, dropQueued, now bool) int {
	code := controlCmdLanes(e, cfg, "stop", note, lanes, dropQueued)
	folder, folderErr := holdFolder(cfg)
	if code == exitFailed && folderErr == nil && controlUnusableAsAFile(folder) {
		if now {
			e.errf("%s", turnWithoutControlLine(endTurnWithoutControl(e.ctx, cfg)))
		} else {
			e.errf("%s", controlUnusableTry)
		}
		return code
	}
	saved := code == exitOK || code == exitFailed && folderErr == nil && stopIsSaved(cfg)
	if _, changed := configChanged(cfg); changed && saved {
		r, _ := stopNow(e.ctx, cfg, stopNowWait, "")
		printStopNow(e.stdout, cfg, r, lanes)
		return code
	}
	if saved && targetChanged(cfg) {
		fmt.Fprintln(e.stdout, stopTargetLine)
		fmt.Fprintln(e.stdout, stopTargetEndIt)
		if now {
			return exitFailed
		}
		return code
	}
	if !saved || !now {
		if code == exitOK && lanes {
			fmt.Fprintln(e.stdout, "the next check carries out the stop, and stops the lanes")
			if dropQueued {
				fmt.Fprintln(e.stdout, "it also deletes the messages queued in lanes that have not started; their text is not kept")
			}
		}
		return code
	}
	caller := os.Getenv("BB_THREAD_ID")
	if caller != "" {
		fmt.Fprintf(e.stdout, "this command runs in BB thread %s; if the stop covers it, it is stopped last, and if that ends this command the next check finishes the rest\n", caller)
	}
	r, err := stopNow(e.ctx, cfg, stopNowWait, caller)
	printStopNow(e.stdout, cfg, r, lanes)
	if r.failed(err) {
		e.errf("stop saved, but not carried out now: %v; the next check carries it out", err)
		return exitFailed
	}
	return code
}

func stopChangedTurn(asked, ended bool) []string {
	switch {
	case ended:
		return []string{stopTurnEnded}
	case asked:
		return []string{stopTurnAsked, stopChangedEndIt}
	}
	return []string{stopChangedLine, stopChangedEndIt}
}

func stopChangedLines(lanes, asked, ended bool) []string {
	lines := stopChangedTurn(asked, ended)
	if lanes {
		lines = append(lines, stopChangedLanes)
	}
	lines = append(lines, stopChangedMove)
	if !ended {
		lines = append(lines, stopChangedEarlier)
	}
	return lines
}

func printStopNow(w io.Writer, cfg *config.Config, r stopNowResult, lanes bool) {
	if r.Why == configChangedReason {
		for _, line := range stopChangedLines(lanes, r.TurnAsked, r.TurnEnded) {
			fmt.Fprintln(w, line)
		}
	} else if r.Why == targetChangedReason {
		fmt.Fprintln(w, stopTargetLine)
		fmt.Fprintln(w, stopTargetEndIt)
	} else if r.CarriedOut == "now" {
		fmt.Fprintf(w, "stop carried out now: %s (%s)\n", r.Action, r.Reason)
	} else {
		fmt.Fprintf(w, "stop saved and left to the loop's checks: %s\n", leftBecause(cfg, r.Why))
	}
	if r.Why != configChangedReason && r.TurnAsked {
		fmt.Fprintln(w, turnWithoutControlLine(r.TurnAsked, r.TurnEnded))
	}
	if l := r.Lanes; l != nil {
		fmt.Fprintln(w, describeLaneStop(*l))
	}
	for _, warning := range r.Warnings {
		fmt.Fprintf(w, "warning: %s\n", warning)
	}
}

func leftBecause(cfg *config.Config, why string) string {
	switch why {
	case "check_running":
		return fmt.Sprintf("a check of %s was running for all of %s; one that read control.json before the stop was saved does not carry it out, and the next one does", cfg.Loop.Name, stopNowWait)
	case "session_claimed":
		return "another loop's check is acting on this session; the next check stops it"
	case "cancelled":
		return "the command was cancelled before it could take the check lock"
	case "sources_changed":
		return "the loaded configuration or fallbacks changed on disk; the next check, with the current files, carries it out"
	case "lock_unavailable":
		return "the check lock could not be taken"
	case "bb_not_found":
		return "bb could not be found from here; the next check carries out the stop, and stops the lanes if they were asked for"
	}
	return "the next check carries it out"
}

func laneStopShort(l state.LaneStop) bool {
	failed := 0
	for _, n := range l.Failed {
		failed += n
	}
	return failed > 0 || l.NotChecked > 0 || l.NotCheckedAtLeast
}

func describeLaneStop(l state.LaneStop) string {
	switch l.Outcome {
	case "not_applicable":
		return "lanes: not applicable; this adapter has no child conversations"
	case "dry_run":
		return "lanes: would be looked at and stopped (dry run)"
	}
	failed, classes := 0, []string{}
	for c, n := range l.Failed {
		failed += n
		classes = append(classes, fmt.Sprintf("%s %d", c, n))
	}
	sort.Strings(classes)
	notChecked := fmt.Sprint(l.NotChecked)
	if l.NotCheckedAtLeast {
		notChecked = "at least " + notChecked
	}
	s := fmt.Sprintf("lanes: %d stopped, %d already idle, %d left to another loop, %d failed, %s not checked", l.Stopped, l.AlreadyIdle, l.OtherLoop, failed, notChecked)
	if len(classes) > 0 {
		s += " (" + strings.Join(classes, ", ") + ")"
	}
	if l.RetriesCancelled > 0 {
		s += fmt.Sprintf("; %d queued provider retry(s) cancelled", l.RetriesCancelled)
	}
	if l.QueuedNotCancelled > 0 {
		s += fmt.Sprintf("; %d queued retry(s) not cancelled; "+supervise.LaneMayStartAgain, l.QueuedNotCancelled)
	}
	if l.UndeliveredKept > 0 {
		s += fmt.Sprintf("; kept %d message(s) that were never delivered; "+supervise.LaneMayStartAgain, l.UndeliveredKept)
	}
	if l.SupersededKept > 0 {
		s += fmt.Sprintf("; kept %d message(s) that were never delivered; "+supervise.BBNeverSendsIt, l.SupersededKept)
	}
	if l.OtherQueuedKept > 0 {
		s += fmt.Sprintf("; %d stopped lane(s) still have messages queued that are not retries; BB may run them", l.OtherQueuedKept)
	}
	if l.ListingsUnread > 0 {
		s += fmt.Sprintf("; %d listing(s) could not be read in full, so not every lane below them was checked", l.ListingsUnread)
	}
	if l.NotStarted > 0 {
		s += fmt.Sprintf("; %d not started: %d queued message(s) kept; BB may run them", l.NotStarted, l.QueuedKept)
	}
	if l.Dequeued > 0 {
		s += fmt.Sprintf("; %d queued message(s) deleted from %d lane(s), their text not kept", l.QueuedDeleted, l.Dequeued)
	}
	switch {
	case l.Outcome != "incomplete":
	case l.IncompleteBecause == "listing":
		s += "; a lane listing could not be read, so the next check tries again"
	default:
		s += "; not finished in this check's time, the next check goes on"
	}
	return s
}

var stopWarningCodes = []struct{ match, code, words string }{
	{"lane stops cannot be recorded", "lane_stops_unrecorded", "lane stops could not be recorded before they were made; they were made anyway"},
	{"a lane stop could not be recorded", "lane_stop_unrecorded", "a lane stop could not be recorded before it was made; a later check may make it again"},
	{"cannot cancel a queued provider retry", "provider_retry_cancel_unsupported", "this BB cannot cancel a queued provider retry"},
	{"not finished in this check's time", "lanes_out_of_time", "the lanes were not all reached in the time given; the next check goes on"},
	{"a lane listing could not be read", "lane_listing_unreadable", "a lane listing could not be read; the next check tries again"},
	{"it is stopped last", "caller_stopped_last", "this command's own thread is stopped last"},
	{"reports disabled", "reports_disabled", "reports could not be set up, so none was sent"},
	{"the stop could not be recorded", "stop_unrecorded", "the stop could not be recorded before it was made"},
	{"session claim", "session_claim_unavailable", "the session claim could not be taken; the stop went ahead without it"},
}

func stopWarningCode(w string) string {
	for _, c := range stopWarningCodes {
		if strings.Contains(w, c.match) {
			return c.code
		}
	}
	return "check_warning"
}

func stopWarningWords(code string) string {
	for _, c := range stopWarningCodes {
		if c.code == code {
			return c.words
		}
	}
	return "the stop check recorded a warning; looptender status shows it"
}
