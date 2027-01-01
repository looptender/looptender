package supervise

import (
	"fmt"
	"strings"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

const childErrorEvent = "child_error"

const childErrorMaxReports = 3

const childErrorMaxCovered = 200

func (t *tick) reportChildErrors(target string, obs decide.Observation) {
	if t.opts.DryRun || t.res.Target != target || obs.Gone {
		return
	}
	t.keyChildRecords(obs)
	complete := !obs.ChildrenUnverified
	prev := t.st.ChildErrorReport
	var covered []decide.CoveredChild
	reports := 0
	if prev != nil {
		covered, reports = prev.Children, prev.Reports
	}
	errored, keyedErrored := t.childHashes(obs.ErroredChildren)
	healthy, keyedHealthy := t.childHashes(obs.HealthyChildren)
	if !keyedErrored || !keyedHealthy {
		return
	}
	kept, unreported := decide.CoveredChildren(errored, healthy, covered, complete, t.now, t.loop.Progress.MinWakeInterval.Duration)
	if len(kept) == 0 {
		reports = 0
		if len(unreported) == 0 {
			t.st.ChildErrorReport = nil
			return
		}
	}
	subscribed := t.loop.Report.ReportsEvent(childErrorEvent)
	outcome := decide.ChildErrorReport(len(unreported), reports, childErrorMaxReports, subscribed)
	if outcome == decide.ChildReportNone {
		if prev != nil {
			prev.Children = kept
		}
		return
	}
	rec := &state.ChildErrorReport{Children: kept, Reports: reports, Outcome: string(outcome), DetectedAt: t.now,
		Errored: len(obs.ErroredChildren), Running: obs.ActiveChildren, Complete: complete}
	switch outcome {
	case decide.ChildReportNotSubscribed:
		if prev != nil && prev.Outcome == state.ChildReportNotSubscribed {
			rec.DetectedAt = prev.DetectedAt
		}
		t.st.ChildErrorReport = rec
		return
	case decide.ChildReportCapped:
		rec.Children = decide.CoverChildren(kept, unreported, t.now, childErrorMaxCovered)
		t.st.ChildErrorReport = rec
		return
	}
	rec.Children, rec.Reports = decide.CoverChildren(kept, unreported, t.now, childErrorMaxCovered), reports+1
	if !t.canReport(childErrorEvent) {
		t.warn("report %s put off to the next check: the network is down or no time is left in this one", childErrorEvent)
		return
	}
	saved, err := state.Load(t.loop.StateDir)
	if err == nil {
		saved.ChildErrorReport = rec
		err = state.Save(t.loop.StateDir, saved)
	}
	if err != nil {
		t.warn("report %s: not sent because the episode could not be recorded", childErrorEvent)
		return
	}
	t.st.ChildErrorReport = rec
	listing := "The child listing was complete."
	if !complete {
		listing = "The child listing was incomplete, so both counts are lower bounds."
	}
	does := "keepgoing does not retry or message child threads, and stops one only when a person asks with stop --lanes"
	if t.laneRecoveryOn {
		does = "keepgoing does not message child threads, and stops one only when a person asks with stop --lanes; under bb.children.retry_errored it asks BB to retry the failed turn of one it saw working, a bounded number of times"
	}
	if MovesLanes(t.loop, t.cfg.FallbackSet) {
		does += "; with lanes: same on a step it changes the model of a lane it saw working that stopped at a usage limit, and tells that lane to continue"
		does = strings.Replace(does, "retry or message child threads,", "otherwise retry or message child threads,", 1)
		does = strings.Replace(does, "not message child threads,", "not otherwise message child threads,", 1)
	}
	text := fmt.Sprintf("%s: %d direct child thread(s) of the supervised thread are in error and %d are still running. %s %s; whether that work is retried or replaced is up to the supervised session or a person.",
		t.loop.Name, rec.Errored, rec.Running, listing, does)
	if rec.Reports > 1 {
		text += " More children have failed since the last report for this episode."
	}
	ctx, cancel, ok := t.reportContext(childErrorEvent, text)
	if !ok {
		return
	}
	defer cancel()
	err = t.opts.Reporter.Report(ctx, report.Event{Type: childErrorEvent, Loop: t.loop.Name, Text: text, At: t.now,
		Data: map[string]any{"erroredChildren": rec.Errored, "runningChildren": rec.Running, "listingComplete": complete, "report": rec.Reports}})
	if err != nil {
		rec.Outcome = state.ChildReportFailed
		t.warn("report %s: %v", childErrorEvent, err)
	}
}
