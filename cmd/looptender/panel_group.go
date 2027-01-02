package main

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

const (
	panelGroupKey   = "all"
	panelGroupShown = 8

	panelGroupOnlyMax = 16
)

var panelGroupActions = map[string]bool{"pause": true, "stop": true}

const panelGroupParallel = 8

type panelGroupItem struct {
	Key, Name, ID string
	Fits          bool
	why           string
	digest        string
	stop          *stopChoices
	loop          dockLoop
	reach         supervise.StopReach
	cutsNow       bool
	configChanged bool
	targetChanged bool
	endsTurn      bool
	outside       string
}

func (it panelGroupItem) lanes() bool {
	if it.stop == nil {
		return false
	}
	for _, o := range it.stop.Options {
		if o.Lanes && !o.DropQueued {
			return true
		}
	}
	return false
}
func (it panelGroupItem) now() bool { return it.stop != nil && it.stop.Immediately }

type panelGroupReviewed struct {
	studio  panelPreview
	preview panelPreview
	items   []panelGroupItem
}

type panelGroupTarget struct {
	Key, Digest string
	Lanes, Now  bool
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func panelGroupReview(ctx context.Context, registryDir string, reader *dockReader, action string, now time.Time) (panelGroupReviewed, *panelResult) {
	return panelGroupReviewOnly(ctx, registryDir, reader, action, now, nil)
}

func panelGroupReviewOnly(ctx context.Context, registryDir string, reader *dockReader, action string, now time.Time, only []string) (panelGroupReviewed, *panelResult) {
	if len(only) > 0 && action != "pause" {
		return panelGroupReviewed{}, &panelResult{Outcome: "refused", Text: "Only a pause can be reviewed for a list of loops. Nothing was changed."}
	}
	if !panelGroupActions[action] {
		return panelGroupReviewed{}, &panelResult{Outcome: "refused", Text: "This change cannot be made to every loop at once. Nothing was changed."}
	}
	dir, err := registryDirectory(registryDir)
	if err != nil {
		return panelGroupReviewed{}, &panelResult{Outcome: "refused", Text: "The list of loops could not be read. Nothing was changed.", Retry: true}
	}
	f, err := registry.Load(dir)
	if err != nil {
		return panelGroupReviewed{}, &panelResult{Outcome: "refused", Text: "The list of loops could not be read. Nothing was changed.", Retry: true}
	}
	report := reader.read(ctx, false)
	order := map[string]int{}
	phrase := map[string]string{}
	seen := map[string]dockLoop{}
	for i, l := range report.Loops {
		order[l.Key], phrase[l.Key], seen[l.Key] = i, l.Phrase, l
	}
	var items []panelGroupItem
	for _, e := range f.Entries {
		it := panelGroupItem{Key: dockKey(e.ID), Name: clip(e.Loop, dockMaxText), ID: e.ID, reach: supervise.StopReachUnknown}
		it.loop = seen[it.Key]
		if heldOutside(e, action) {
			it.why = "already"
			items = append(items, it)
			continue
		}
		if stateFolderUnknown(e) {
			it.Fits, it.outside, it.configChanged = true, outsideFolder, true
			items = append(items, it)
			continue
		}
		ctl, why := panelReadControl(e.StateDir)
		switch {
		case why != "" && panelGroupLocal(e, action):
			it.why = "local"
		case why != "":
			it.Fits, it.outside = true, outsideControls
		case panelGroupArchived(e.StateDir, ctl):
			it.why = "archived"
		case action == "pause" && ctl.Paused, action == "stop" && ctl.Stop:
			it.why = "already"
		case panelGroupLocal(e, action):
			it.why = "local"
		case !panelGroupConfigured(e, action):
			it.Fits, it.outside, it.configChanged = true, outsideConfig, true
		default:
			it.Fits, it.digest = true, controlDigest(ctl)
		}
		items = append(items, it)
	}
	if len(only) > 0 {
		var named []panelGroupItem
		for _, it := range items {
			if slices.Contains(only, it.Key) {
				named = append(named, it)
			}
		}
		if len(named) != len(only) {
			return panelGroupReviewed{}, &panelResult{Outcome: "refused", Text: "A loop on this list is no longer registered. Ask again. Nothing was changed.", Retry: true}
		}
		items = named
	}
	if len(items) == 0 {
		return panelGroupReviewed{}, &panelResult{Outcome: "refused", Text: "No loops are registered. Nothing was changed."}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Fits != items[j].Fits {
			return items[i].Fits
		}
		oi, iok := order[items[i].Key]
		oj, jok := order[items[j].Key]
		if iok != jok {
			return iok
		}
		return oi < oj
	})
	if action == "stop" {
		panelGroupStopChoices(ctx, f.Entries, items)
	}
	fits, already, fixed, archived := 0, 0, 0, 0
	for _, it := range items {
		switch {
		case it.Fits:
			fits++
		case it.why == "archived":
			archived++
		case it.why == "already":
			already++
		default:
			fixed++
		}
	}
	var rest []string
	if already > 0 {
		rest = append(rest, fmt.Sprintf("%d %s already %s", already, plural(already, "is", "are"), panelGroupHeld[action]))
	}
	if fixed > 0 {
		rest = append(rest, fmt.Sprintf("%d cannot be %s from here while a local control record holds %s", fixed, panelDone[action], plural(fixed, "it", "them")))
	}
	if archived > 0 {
		rest = append(rest, fmt.Sprintf("%d %s archived and left as %s", archived, plural(archived, "is", "are"), plural(archived, "it is", "they are")))
	}
	if fits == 0 {
		return panelGroupReviewed{}, &panelResult{Outcome: "refused", Text: "No loop can be " + panelDone[action] + " now: " + panelJoin(rest) + ". Nothing was changed."}
	}
	summary := fmt.Sprintf("%ss %d of %d %s", panelActions[action], fits, len(items), plural(len(items), "loop", "loops"))
	if len(rest) > 0 {
		summary += "; " + panelJoin(rest)
	}
	summary += "."
	expires := now.Add(panelHoldFormTTL)
	title := panelActions[action] + " all loops?"
	if len(only) > 0 {
		title = fmt.Sprintf("%s %d %s?", panelActions[action], fits, plural(fits, "loop", "loops"))
	}
	p := panelPreview{Action: action, Key: panelGroupKey, Title: title, Lines: []dockText{},
		Confirm: fmt.Sprintf("%s %d %s", panelActions[action], fits, plural(fits, "Loop", "Loops")), ExpiresAt: expires,
		Lost:    "looptender could not confirm which loops were " + panelDone[action] + ". Check each loop's state before doing anything else.",
		Refused: "The panel refused this request before doing anything. Nothing was changed."}
	add := func(a ...any) { p.Lines = append(p.Lines, txt(a...)) }
	itemLines := panelGroupItemLines(items, phrase, action)
	for _, l := range itemLines {
		add(l)
	}
	add(summary)
	if action == "stop" {
		var lines []string
		p.Stop, lines = panelGroupStopReview(items)
		for _, l := range lines {
			add(l)
		}
	} else {
		add("looptender sends each loop it pauses nothing until that loop is resumed. A check already running finishes. Routes, notes, other holds and ownership do not change.")
	}
	add("If a loop's control record changes before you confirm, that loop is not changed and you are asked to review it again; the others are " + panelDone[action] + ".")
	add("This review expires ", dockUntil(now, expires), ".")
	return panelGroupReviewed{preview: p, studio: studioGroupHoldReview(p, items, summary), items: items}, nil
}

func panelGroupItemLines(items []panelGroupItem, phrase map[string]string, action string) []string {
	var out []string
	for i, it := range items {
		if i == panelGroupShown {
			out = append(out, fmt.Sprintf("And %d more.", len(items)-panelGroupShown))
			break
		}
		out = append(out, panelGroupItemLine(it, phrase[it.Key], action))
	}
	return out
}

const panelGroupUnendedReview = " will be sent nothing more, but a running turn is not ended: its configuration changed or its record cannot be read."

const panelGroupTargetReview = " will be sent nothing more, but a running turn is not ended: its configuration names another conversation than the one the loop was moved to."

func panelGroupUnendedLine(n int) string {
	return fmt.Sprintf("A running turn of %d %s is not ended, because the configuration changed, names another conversation than the loop was moved to, or its record cannot be read. Stop it where it runs, for example in BB.", n, plural(n, "loop", "loops"))
}

func panelGroupAskedLine(n int) string {
	return fmt.Sprintf("The running turn of %d %s was asked to end, but looptender did not see it end. Stop it where it runs, for example in BB.", n, plural(n, "loop", "loops"))
}

const panelGroupEndsReview = " will be stopped: the turn that is running now is ended when you confirm, from looptender's own records, because its configuration changed."

func panelGroupEndsLine(items []panelGroupItem) string {
	n := 0
	for _, it := range items {
		if it.Fits && it.endsTurn {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("The running turn of %d %s whose configuration changed is ended when you confirm, from looptender's own records.", n, plural(n, "loop", "loops"))
}

func panelGroupUnended(items []panelGroupItem) int {
	n := 0
	for _, it := range items {
		if it.Fits && it.configChanged && !it.endsTurn {
			n++
		}
	}
	return n
}

func panelGroupItemLine(it panelGroupItem, phrase, action string) string {
	done := panelDone[action]
	name := it.Name
	if it.Fits && phrase != "" {
		name += " (" + phrase + ")"
	}
	switch {
	case it.Fits && it.outside != "":
		return name + panelGroupOutsideReview(done, it.outside)
	case it.Fits && action == "stop" && it.endsTurn:
		return name + panelGroupEndsReview
	case it.Fits && action == "stop" && it.targetChanged:
		return name + panelGroupTargetReview
	case it.Fits && action == "stop" && it.configChanged:
		return name + panelGroupUnendedReview
	case it.Fits && action == "stop" && it.stop != nil && it.stop.Lanes != nil && *it.stop.Lanes > 0:
		n := *it.stop.Lanes
		more := ""
		if it.stop.LanesAtLeast {
			more = " or more"
		}
		return fmt.Sprintf("%s will be stopped; %d%s of its lanes %s running.", name, n, more, plural(n, "is", "are"))
	case it.Fits && action == "stop" && it.lanes() && it.stop.Lanes == nil && it.now():
		return name + " will be stopped; its lanes could not be counted from here."
	case it.Fits && action == "stop" && it.lanes() && it.stop.Lanes == nil:
		return name + " will be stopped; its lanes could not be counted from here, and its next check stops them."
	case it.Fits:
		return name + " will be " + done + "."
	case it.why == "already":
		return it.Name + " is already " + panelGroupHeld[action] + "."
	case it.why == "archived":
		return it.Name + " is archived and is left as it is."
	}
	return it.Name + " will not be " + done + ": it is under a local control record."
}

func panelGroupOutsideReview(done, kind string) string {
	return " will be " + done + "; that is saved outside its own controls, because " + strings.Replace(outsideWhy(kind), "this loop's", "its", 1) + "."
}

var panelGroupHeld = map[string]string{"pause": "paused", "stop": "stopped"}

func panelGroupStopChoices(ctx context.Context, entries []registry.Entry, items []panelGroupItem) {
	byID := map[string]registry.Entry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, panelGroupParallel)
	for i := range items {
		if !items[i].Fits || items[i].outside == outsideFolder {
			continue
		}
		cfg, ok := clientHoldConfig(byID[items[i].ID])
		if !ok {
			continue
		}
		wg.Add(1)
		go func(it *panelGroupItem) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			it.stop, _ = stopChoicesFor(ctx, cfg, nil)
			if _, it.configChanged = configChanged(cfg); it.configChanged {
				it.endsTurn = recordedTurnRuns(cfg)
				return
			}
			if targetChanged(cfg) {
				it.configChanged, it.targetChanged = true, true
				return
			}
			it.reach = supervise.CurrentStopReach(cfg)
			it.cutsNow = studioStopsNow(cfg, it.reach)
		}(&items[i])
	}
	wg.Wait()
}

func panelGroupStopReview(items []panelGroupItem) (*stopChoices, []string) {
	fits, now, withLanes, changedLanes, counted, lanes, queued, atLeast := 0, 0, 0, 0, 0, 0, 0, false
	for _, it := range items {
		if !it.Fits {
			continue
		}
		fits++
		if it.now() {
			now++
		}
		if it.lanes() && it.configChanged {
			changedLanes++
		} else if it.lanes() {
			withLanes++
			if it.stop.Lanes != nil {
				counted++
				lanes += *it.stop.Lanes
				atLeast = atLeast || it.stop.LanesAtLeast
			}
		}
		if it.stop != nil && it.stop.Queued != nil {
			queued += *it.stop.Queued
		}
	}
	var lines []string
	unended := panelGroupUnended(items)
	ends := panelGroupEndsLine(items)
	timed := 0
	for _, it := range items {
		if it.Fits && !it.configChanged {
			timed++
		}
	}
	switch {
	case timed == 0 && fits > 0:
	case now == timed:
		lines = append(lines, "Each stop is carried out when you confirm, as a check does it; this review cannot confirm that the sessions stopped. If a check of a loop is running then, that check or the next one does it.")
	case now == 0:
		lines = append(lines, "Each loop's next check carries out its stop; this review cannot confirm that the sessions stopped.")
	default:
		lines = append(lines, fmt.Sprintf("%d of the stops are carried out when you confirm, as a check does it; the other %d at %s next check.", now, timed-now, plural(timed-now, "its", "their")))
	}
	if unended > 0 {
		lines = append(lines, panelGroupUnendedLine(unended))
	}
	if ends != "" {
		lines = append(lines, ends)
	}
	var c *stopChoices
	if now > 0 || withLanes+changedLanes > 0 {
		c = &stopChoices{Immediately: now > 0, Options: []stopOption{{Label: "Stop the Conversations", Lanes: false}}}
	}
	if withLanes+changedLanes > 0 {
		c.Options = append(c.Options, stopOption{Label: "Stop Them and Their Lanes", Lanes: true})
	}
	if withLanes > 0 {
		line := fmt.Sprintf("Stop Them and Their Lanes also stops the lanes of the %d %s that %s them", withLanes, plural(withLanes, "loop", "loops"), plural(withLanes, "has", "have"))
		if withLanes == fits {
			line = "Stop Them and Their Lanes also stops each loop's lanes"
		}
		more := ""
		if atLeast {
			more = " or more"
		}
		switch {
		case counted == 0:
			line += "; how many are running could not be counted from here."
		case counted == withLanes:
			line += fmt.Sprintf(": %d%s %s running now.", lanes, more, plural(lanes, "is", "are"))
		default:
			line += fmt.Sprintf(": %d%s running now in the %d whose lanes could be counted.", lanes, more, counted)
		}
		if withLanes+changedLanes < fits {
			line += " The others stop their conversation alone."
		}
		lines = append(lines, line, "Each loop's lanes are stopped as its own stop would: 3 levels down, 50 threads in all, leaving another loop's lanes to it.")
	} else if changedLanes == 0 {
		lines = append(lines, "This stops each conversation only: no loop here has lanes looptender can stop.")
	}
	if changedLanes > 0 {
		lines = append(lines, fmt.Sprintf("For the %d %s whose configuration changed or whose record cannot be read, Stop Them and Their Lanes saves the request for the lanes too, but they keep running until a check carries out the saved stop.", changedLanes, plural(changedLanes, "loop", "loops")))
	}
	if queued > 0 {
		lines = append(lines, fmt.Sprintf("%d %s queued in lanes that have not started. Stopping the lanes keeps them, and BB may run them; to delete them, stop each loop on its own.", queued, plural(queued, "message is", "messages are")))
	}
	lines = append(lines, "Nothing is sent to a stopped loop until it is resumed.")
	return c, lines
}

type panelGroupResult struct {
	Outcome string        `json:"outcome"`
	Text    string        `json:"text"`
	Lines   []string      `json:"lines"`
	Retry   bool          `json:"retry,omitempty"`
	Loops   []panelLoopTo `json:"loops"`
}

type panelLoopTo struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Outcome string `json:"outcome"`
	Text    string `json:"text"`
	now     bool
	why     string
	lanes   bool
	laneR   *state.LaneStop
	own     bool
	unsure  bool
	missed  bool
	unended bool
	outside string
	ended   bool
	asked   bool
}

func (g panelGroupResult) saved() bool {
	for _, l := range g.Loops {
		if l.Outcome != "done" {
			return false
		}
	}
	return len(g.Loops) > 0
}

var (
	panelGroupStopNow  = stopNow
	panelGroupSave     = panelApply
	panelGroupStepWait = 5 * time.Second
)

func withinLimit[T any](ctx context.Context, limit time.Duration, step func(context.Context) T) (T, bool) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	done := make(chan T, 1)
	go func() { done <- step(ctx) }()
	select {
	case got := <-done:
		return got, true
	case <-ctx.Done():
	}
	select {
	case got := <-done:
		return got, true
	case <-time.After(200 * time.Millisecond):
		var none T
		return none, false
	}
}

func panelGroupApply(ctx context.Context, registryDir, action, origin, caller string, targets []panelGroupTarget, names map[string]string, lanes bool) panelGroupResult {
	out, save, endNow := panelGroupResult{}, panelGroupSave, panelGroupStopNow
	type later struct {
		i   int
		cfg *config.Config
	}
	var carry []later
	type askedTurn struct {
		i    int
		turn runner.LoopTurn
	}
	var asks []askedTurn
	for _, t := range targets {
		name := names[t.Key]
		var res panelResult
		loop := panelLoopTo{Key: t.Key}
		entry, _, _, ok := panelEntry(registryDir, t.Key)
		if !ok {
			res = panelResult{Outcome: "refused", Text: "This loop is no longer registered. Nothing was changed."}
		} else {
			if name == "" {
				name = clip(entry.Loop, dockMaxText)
			}
			opts := holdOptions{}
			if action == "stop" {
				loop.lanes = lanes && t.Lanes
				opts = holdOptions{Lanes: loop.lanes, LeaveTurn: true}
			}
			r, answered := withinLimit(ctx, panelGroupStepWait, func(ctx context.Context) clientHoldReport {
				return save(ctx, registryDir, entry.ID, action, origin, caller, t.Digest, opts)
			})
			res = panelOutcome(action, r)
			if !answered {
				res = panelResult{Outcome: "uncertain"}
			}
			loop.outside = r.outside
			if action == "stop" && res.Outcome == "done" && outsideTurnGoesOn(r.outside) && !r.TurnEnded {
				loop.unended, loop.why = true, r.LeftBecause
			}
			if r.ControlSave == "confirmed" && r.LeftBecause == configChangedReason {
				loop.unended, res.Outcome = true, "done"
				loop.why = configChangedReason
				if cfg, ok := clientHoldConfig(entry); ok {
					if turn, asked := askRecordedTurn(cfg); asked {
						loop.asked = true
						asks = append(asks, askedTurn{len(out.Loops), turn})
					}
				}
			}
			if r.ControlSave == "confirmed" && r.LeftBecause == targetChangedReason {
				loop.unended, loop.why, res.Outcome = true, targetChangedReason, "done"
			}
			if !loop.unended && action == "stop" && res.Outcome == "done" && t.Now {
				if cfg, ok := clientConfig(entry); ok {
					id, isSession := session.Of(cfg.Loop.Agent)
					loop.own = caller != "" && isSession && id.Kind == "bb" && id.ID == caller
					carry = append(carry, later{len(out.Loops), cfg})
				} else {
					loop.why = "sources_changed"
				}
			}
		}
		loop.Name, loop.Outcome, loop.Text = name, res.Outcome, res.Text
		out.Loops = append(out.Loops, loop)
	}
	sort.SliceStable(carry, func(i, j int) bool { return !out.Loops[carry[i].i].own && out.Loops[carry[j].i].own })
	for _, c := range carry {
		type stopped struct {
			r   stopNowResult
			err error
		}
		got, answered := withinLimit(ctx, 2*stopNowWait, func(ctx context.Context) stopped {
			r, err := endNow(ctx, c.cfg, stopNowWait, caller)
			return stopped{r, err}
		})
		r, err := got.r, got.err
		l := &out.Loops[c.i]
		if !answered {
			l.missed = true
			continue
		}
		l.now, l.why, l.laneR, l.unended = r.CarriedOut == "now" || r.TurnEnded, r.Why, r.Lanes, r.Why == configChangedReason && !r.TurnEnded
		l.ended, l.asked = r.TurnEnded, r.TurnAsked
		switch {
		case err != nil && l.now:
			l.now, l.unsure, l.Outcome = false, true, "uncertain"
		case l.why == "cancelled":
			l.missed = true
		}
	}
	turns := make([]runner.LoopTurn, len(asks))
	for i, a := range asks {
		turns[i] = a.turn
	}
	for i, ended := range runner.LoopTurnsEnded(ctx, turns) {
		l := &out.Loops[asks[i].i]
		l.now, l.ended, l.unended = ended, ended, !ended
	}
	for i := range out.Loops {
		l := &out.Loops[i]
		l.Text = panelGroupLoopText(l.Name, action, panelResult{Outcome: l.Outcome, Text: l.Text}, *l)
	}
	return panelGroupTotal(action, out)
}

func panelGroupLoopText(name, action string, res panelResult, l panelLoopTo) string {
	if res.Outcome == "done" && action == "stop" {
		own := ""
		if l.own {
			own = " (the loop of this conversation, stopped last)"
		}
		if l.outside != "" && !l.now && !l.asked && !l.missed {
			text := outsideOutcome(action, l.outside)
			return name + own + ": " + strings.ToLower(text[:1]) + text[1:]
		}
		if l.unended {
			what := "a running turn is not ended"
			if l.asked {
				what = "its running turn was asked to end and was not seen to end"
			}
			if l.lanes {
				what += " and its lanes keep running"
			}
			why := "its configuration changed or its record cannot be read"
			if l.why == targetChangedReason {
				why = "its configuration names another conversation than the one the loop was moved to"
			}
			return name + own + ": stop saved, so nothing more is sent, but " + what + "; " + why + "."
		}
		if l.now {
			text := name + own + ": stopped now" + panelGroupLaneText(l) + "."
			if l.outside != "" {
				text += " " + savedOutsideText(action, l.outside)
			}
			return text
		}
		if l.missed {
			return name + own + ": not stopped yet; the time to stop it here ran out. The stop is saved, so nothing more is sent, and its next check carries it out."
		}
		with := ""
		if l.lanes {
			with = ", with its lanes"
		}
		why := map[string]string{
			"check_running":   "a check of it was running, so that check or the next one carries it out",
			"session_claimed": "another loop's check is acting on its session, so its next check carries it out",
			"bb_not_found":    "bb could not be found from here, so its next check carries it out",
			"cancelled":       "there was no time left to carry it out here, so its next check does",
		}[l.why]
		if why == "" && l.why != "" {
			why = "it could not be carried out here, so its next check does"
		}
		if why == "" {
			why = "its next check carries it out"
		}
		return name + own + ": stop requested" + with + "; " + why + "."
	}
	if l.unsure {
		return name + ": stop saved, so nothing more is sent, but looptender could not confirm that a running turn was cut off; its next check tries again."
	}
	switch res.Outcome {
	case "done":
		if l.outside != "" {
			text := outsideOutcome(action, l.outside)
			return name + ": " + strings.ToLower(text[:1]) + text[1:]
		}
		return name + ": " + panelDone[action] + "."
	case "review_again":
		return name + ": changed since you reviewed it, so it was not " + panelDone[action] + "; review it again."
	case "uncertain":
		return name + ": looptender could not confirm whether it was " + panelDone[action] + "; check it before anything else."
	}
	return name + ": not " + panelDone[action] + ". " + res.Text
}

func panelGroupLaneText(l panelLoopTo) string {
	if !l.lanes {
		return ""
	}
	if l.ended {
		return "; its lanes are not stopped now and keep running until a check carries out the saved stop, because its configuration changed"
	}
	r := l.laneR
	if r == nil {
		return "; its lanes were not reached, and its next check goes on"
	}
	failed := 0
	for _, n := range r.Failed {
		failed += n
	}
	if panelGroupLanesComplete(l) {
		if r.Stopped == 0 {
			return "; none of its lanes was running"
		}
		return fmt.Sprintf("; %d running %s stopped", r.Stopped, plural(r.Stopped, "lane", "lanes"))
	}
	if r.Stopped+failed > 0 {
		return fmt.Sprintf("; %d of %d lanes stopped, lanes not all reached, and its next check goes on", r.Stopped, r.Stopped+failed)
	}
	return "; lanes not all reached, and its next check goes on"
}

func panelGroupLanesComplete(l panelLoopTo) bool {
	if !l.lanes || !l.now {
		return true
	}
	r := l.laneR
	if r == nil {
		return false
	}
	failed := 0
	for _, n := range r.Failed {
		failed += n
	}
	return (r.Outcome == "done" || r.Outcome == "not_applicable") && failed == 0 && r.NotChecked == 0 && r.ListingsUnread == 0
}

func panelGroupTotal(action string, out panelGroupResult) panelGroupResult {
	counts := map[string]int{}
	now, requested, short, unended, asked, lanesLeft := 0, 0, 0, 0, 0, 0
	for _, l := range out.Loops {
		counts[l.Outcome]++
		if l.Outcome == "done" && action == "stop" {
			switch {
			case l.now:
				now++
			case l.unended:
				unended++
				if l.asked {
					asked++
				}
			default:
				requested++
			}
			if !panelGroupLanesComplete(l) || l.missed {
				short++
				if l.ended {
					lanesLeft++
				}
			}
		}
	}
	n, done := len(out.Loops), counts["done"]
	verb := strings.ToUpper(panelDone[action][:1]) + panelDone[action][1:]
	var failures []string
	if c := counts["review_again"]; c > 0 {
		failures = append(failures, fmt.Sprintf("%d %s a new review", c, plural(c, "needs", "need")))
		out.Retry = true
	}
	if c := counts["refused"]; c > 0 {
		failures = append(failures, fmt.Sprintf("%d %s refused", c, plural(c, "was", "were")))
	}
	if c := counts["uncertain"]; c > 0 {
		failures = append(failures, fmt.Sprintf("%d could not be confirmed", c))
	}
	switch {
	case action == "stop" && done == n && unended == 0:
		switch {
		case requested == 0:
			out.Text = fmt.Sprintf("Stopped %d %s now.", n, plural(n, "loop", "loops"))
		case now == 0:
			out.Text = fmt.Sprintf("Stop requested for %d %s; %s next check carries it out.", n, plural(n, "loop", "loops"), plural(n, "its", "each loop's"))
		default:
			out.Text = fmt.Sprintf("Stopped %d %s now; stop requested for %d, which %s next check carries out.", now, plural(now, "loop", "loops"), requested, plural(requested, "its", "their"))
		}
	case action == "stop":
		var parts []string
		if now > 0 {
			parts = append(parts, fmt.Sprintf("%d stopped now", now))
		}
		if requested > 0 {
			parts = append(parts, fmt.Sprintf("%d with a stop requested for %s next check", requested, plural(requested, "its", "their")))
		}
		if unended > 0 {
			parts = append(parts, fmt.Sprintf("%d with the stop saved", unended))
		}
		out.Text = fmt.Sprintf("Of %d %s: %s.", n, plural(n, "loop", "loops"), panelJoin(append(parts, failures...)))
		if unended > asked {
			out.Text += " " + panelGroupUnendedLine(unended-asked)
		}
		if asked > 0 {
			out.Text += " " + panelGroupAskedLine(asked)
		}
	case done == n:
		out.Text = fmt.Sprintf("%s %d %s.", verb, n, plural(n, "loop", "loops"))
	default:
		out.Text = fmt.Sprintf("%s %d of %d; %s.", verb, done, n, panelJoin(failures))
	}
	missed := 0
	for _, l := range out.Loops {
		if l.missed && l.Outcome == "done" {
			missed++
		}
	}
	if missed > 0 {
		out.Text += fmt.Sprintf(" %d %s not stopped in time here; %s next check stops %s.", missed, plural(missed, "was", "were"), plural(missed, "its", "their"), plural(missed, "it", "them"))
	}
	if lanesLeft > 0 {
		out.Text += fmt.Sprintf(" The lanes of %d of them keep running until a check carries out the saved stop, because %s configuration changed.", lanesLeft, plural(lanesLeft, "its", "their"))
	}
	if lanes := short - missed - lanesLeft; lanes > 0 {
		out.Text += fmt.Sprintf(" Not every lane was reached for %d of them; %s next check goes on.", lanes, plural(lanes, "its", "their"))
	}
	switch {
	case done == n && short+unended == 0:
		out.Outcome = "done"
	case done > 0:
		out.Outcome = "partial"
	case counts["uncertain"] > 0:
		out.Outcome = "uncertain"
	case counts["review_again"] > 0:
		out.Outcome = "review_again"
	default:
		out.Outcome = "refused"
	}
	sorted := append([]panelLoopTo(nil), out.Loops...)
	rank := func(l panelLoopTo) int {
		switch {
		case l.own:
			return 0
		case l.Outcome != "done" || l.unended:
			return 1
		case !panelGroupLanesComplete(l):
			return 2
		}
		return 3
	}
	sort.SliceStable(sorted, func(i, j int) bool { return rank(sorted[i]) < rank(sorted[j]) })
	out.Lines = []string{}
	for i, l := range sorted {
		if i == panelGroupShown {
			out.Lines = append(out.Lines, fmt.Sprintf("And %d more.", n-panelGroupShown))
			break
		}
		out.Lines = append(out.Lines, l.Text)
	}
	return out
}

func panelGroupConfigured(e registry.Entry, _ string) bool {
	_, ok := clientHoldConfig(e)
	return ok
}

func panelGroupLocal(e registry.Entry, action string) bool {
	cfg, ok := clientHoldConfig(e)
	if !ok {
		return false
	}
	gate := map[string]string{"pause": "paused", "stop": "stop"}[action]
	_, local := configuredLocalHold(cfg, gate, e)
	return local
}

func panelGroupArchived(stateDir string, ctl control.File) bool {
	a, _ := loopArchive(stateDir, ctl)
	return a != nil
}
