package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/supervise"
)

func studioLeftOut(items []panelGroupItem) []panelGroupItem {
	var out []panelGroupItem
	for _, it := range items {
		if !it.Fits && it.why != "already" && it.why != "archived" {
			out = append(out, it)
		}
	}
	return out
}

func studioGroupTargets(targets []panelGroupTarget, items []panelGroupItem) []panelGroupTarget {
	cuts := map[string]bool{}
	for _, it := range items {
		cuts[it.Key] = it.cutsNow
	}
	out := slices.Clone(targets)
	for i := range out {
		out[i].Now = cuts[out[i].Key]
	}
	return out
}

func studioLeftOutWhy(items []panelGroupItem) string {
	counts := map[string]int{}
	for _, it := range items {
		counts[it.why]++
	}
	var parts []string
	for _, w := range []struct{ why, words string }{{"busy", "mid-check"}, {"unreadable", "unreadable"}, {"config", "with no readable configuration"}, {"folder", "whose state folder is not known"}, {"local", "under local control"}} {
		if n := counts[w.why]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, w.words))
		}
	}
	return strings.Join(parts, ", ")
}

func studioGroupHoldReview(p panelPreview, items []panelGroupItem, summary string) panelPreview {
	fits, now, queued, alone, unended := 0, 0, 0, 0, panelGroupUnended(items)
	for _, it := range items {
		if !it.Fits {
			continue
		}
		if it.configChanged {
			continue
		}
		fits++
		if it.cutsNow {
			now++
		} else if studioNoSupervisor(it.loop) && it.reach != supervise.StopOnlyChecks && it.reach != supervise.StopOnlyNextSend {
			alone++
		}
		if it.stop != nil && it.stop.Queued != nil {
			queued += *it.stop.Queued
		}
	}
	first := ""
	if left := studioLeftOut(items); len(left) > 0 {
		first = fmt.Sprintf("%d %s left out, not %s (%s). ", len(left), plural(len(left), "loop is", "loops are"), panelDone[p.Action], studioLeftOutWhy(left))
	}
	details := []dockText{txt(summary)}
	for _, l := range studioGroupItemLines(items, p.Action) {
		details = append(details, txt(l))
	}
	all := p.Lines
	if p.Action == "stop" {
		details = append(details, txt("An edit in progress in a turn that is cut off may be left half done."))
		when := "Running turns are cut off when you confirm, or by a check already running."
		switch {
		case now == 0:
			when = "Each loop's next check cuts off a running turn where its agent allows that."
		case now < fits:
			when = fmt.Sprintf("Running turns are cut off where the agent allows: %d %s on confirming, %d at the next check.", now, plural(now, "loop", "loops"), fits-now)
		}
		if alone > 0 {
			when += fmt.Sprintf(" No supervisor is answering for %d of them, so the next check may not come.", alone)
		}
		ends := panelGroupEndsLine(items)
		if unended > 0 || ends != "" {
			line := ends
			if unended > 0 {
				line = strings.TrimSpace(ends + " " + panelGroupUnendedLine(unended))
			}
			if fits == 0 {
				when = line
			} else {
				when += " " + line
			}
			if slices.ContainsFunc(items, func(it panelGroupItem) bool { return it.Fits && it.configChanged && !it.targetChanged }) {
				details = append(details, txt(stopChangedMove), txt(stopChangedEarlier))
			}
		}
		p.Lines = []dockText{
			txt(first + when + " This review cannot confirm that the sessions stopped."),
			txt("Nothing is sent to a stopped loop until you resume it. Lanes keep running" + studioQueued(queued, ", and")),
		}
	} else {
		p.Lines = []dockText{
			txt(first + "Nothing is sent to a paused loop until you resume it."),
			txt("Sessions are not stopped: running turns, running checks and lanes keep going."),
		}
		details = append(details, txt("Routes, notes, other holds and ownership do not change."))
	}
	p.Details = append(details, all[len(all)-2:]...)
	return p
}

func studioGroupItemLines(items []panelGroupItem, action string) []string {
	var out []string
	for _, it := range studioLeftOut(items) {
		out = append(out, panelGroupItemLine(it, "", action))
	}
	shown, more := 0, 0
	for _, it := range items {
		if !it.Fits && it.why != "already" && it.why != "archived" {
			continue
		}
		if shown == panelGroupShown {
			more++
			continue
		}
		shown++
		out = append(out, studioGroupItemLine(it, action))
	}
	if more > 0 {
		out = append(out, fmt.Sprintf("And %d more.", more))
	}
	return out
}

func studioGroupItemLine(it panelGroupItem, action string) string {
	if !it.Fits || (action != "stop" && !it.loop.Observed) {
		return panelGroupItemLine(it, it.loop.Phrase, action)
	}
	name := it.Name
	if it.loop.Phrase != "" {
		name += " (" + it.loop.Phrase + ")"
	}
	switch {
	case it.endsTurn:
		return name + panelGroupEndsReview
	case it.targetChanged:
		return name + panelGroupTargetReview
	case it.configChanged:
		return name + panelGroupUnendedReview
	case it.loop.Observed || it.reach == supervise.StopOnlyChecks:
		return name + " will no longer be checked; its session is never stopped."
	case it.reach == supervise.StopOnlyNextSend:
		return name + " will be sent nothing more; a running turn finishes."
	}
	lanes := it.loop.nativeLanes
	atLeast := it.loop.nativeUnsure
	if it.stop != nil && it.stop.Lanes != nil {
		lanes, atLeast = lanes+*it.stop.Lanes, atLeast || it.stop.LanesAtLeast
	} else if it.lanes() {
		atLeast = true
	}
	switch {
	case it.loop.nativeUnsure && lanes > 0:
		return fmt.Sprintf("%s will be stopped; at least %d of its lanes will keep running, and others could not be read.", name, lanes)
	case it.loop.nativeUnsure:
		return name + " will be stopped; its lanes could not all be read, and any running keep running."
	case lanes > 0 && atLeast:
		return fmt.Sprintf("%s will be stopped; at least %d of its lanes will keep running.", name, lanes)
	case lanes > 0:
		return fmt.Sprintf("%s will be stopped; %d of its lanes will keep running.", name, lanes)
	case atLeast:
		return name + " will be stopped; its lanes could not be counted from here, and any running keep running."
	}
	return name + " will be stopped."
}

func studioGroupResult(action string, g panelGroupResult, reviewed []panelGroupItem) panelGroupResult {
	byKey := map[string]panelGroupItem{}
	for _, it := range reviewed {
		byKey[it.Key] = it
	}
	observed, finishing := 0, 0
	lines := []string{}
	plain := map[string]string{}
	for _, l := range g.Loops {
		it := byKey[l.Key]
		if action != "stop" || l.Outcome != "done" {
			continue
		}
		switch {
		case it.loop.Observed || it.reach == supervise.StopOnlyChecks:
			observed++
			plain[l.Text] = l.Name + ": no longer checked; its session was not stopped."
		case it.reach == supervise.StopOnlyNextSend:
			finishing++
			plain[l.Text] = l.Name + ": sent nothing more; a running turn finishes."
		}
	}
	if observed > 0 {
		g.Text += fmt.Sprintf(" %d of them %s only observed, so %s not stopped.", observed, plural(observed, "is", "are"), plural(observed, "its session was", "their sessions were"))
	}
	if finishing > 0 {
		g.Text += fmt.Sprintf(" %d of them cannot be stopped mid-turn, so a running turn finishes.", finishing)
	}
	left := studioLeftOut(reviewed)
	if n := len(left); n > 0 {
		g.Text += fmt.Sprintf(" %d %s left out and not %s (%s).", n, plural(n, "loop was", "loops were"), panelDone[action], studioLeftOutWhy(left))
		if g.Outcome == "done" {
			g.Outcome = "partial"
		}
	}
	for _, it := range left {
		why := map[string]string{
			"busy":   "looptender was in the middle of a check on it",
			"config": "its configuration could not be read",
			"local":  "it is under a local control record, which only its own coordinator changes",
		}[it.why]
		if why == "" {
			why = "its control record could not be read"
		}
		if it.why == "folder" {
			lines = append(lines, it.Name+": left out, not "+panelDone[action]+"; "+holdWithoutFolderText(it.command))
			continue
		}
		lines = append(lines, it.Name+": left out, not "+panelDone[action]+"; "+why+".")
	}
	for _, l := range g.Lines {
		if p, ok := plain[l]; ok {
			l = p
		}
		lines = append(lines, l)
	}
	g.Lines = lines
	return g
}
