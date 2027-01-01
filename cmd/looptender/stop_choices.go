package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/supervise"
)

type stopChoices struct {
	Lanes        *int         `json:"lanes,omitempty"`
	LanesAtLeast bool         `json:"lanesAtLeast,omitempty"`
	Queued       *int         `json:"queued,omitempty"`
	Immediately  bool         `json:"immediately"`
	Options      []stopOption `json:"options"`
}

type stopOption struct {
	Label      string `json:"label"`
	Lanes      bool   `json:"lanes"`
	DropQueued bool   `json:"dropQueued,omitempty"`
}

const stopCountTimeout = 8 * time.Second

func stopChoicesFor(ctx context.Context, cfg *config.Config, lines []dockText) (*stopChoices, []dockText) {
	if _, changed := configChanged(cfg); changed {
		return stopChoicesUnread(cfg, lines)
	}
	if targetChanged(cfg) {
		return nil, replaceStopLines(replaceNextCheck(lines), false, nil)
	}
	ctx, cancel := context.WithTimeout(ctx, stopCountTimeout)
	defer cancel()
	n := supervise.CountLanes(ctx, cfg, supervise.Options{})
	if !n.Applicable {
		return nil, lines
	}
	c := &stopChoices{Immediately: true, Options: []stopOption{{Label: "Stop the Conversation", Lanes: false}}}
	var lanes []dockText
	if n.Unreachable {
		c.Immediately = false
		c.Options = append(c.Options, stopOption{Label: "Stop It and Its Lanes", Lanes: true})
		lanes = append(lanes, txt("bb could not be found from here; the next check will stop the lanes."))
		return c, replaceStopLines(lines, false, lanes)
	}
	queued := n.Queued
	c.Queued = &queued
	switch {
	case n.Complete && n.Running == 0:
		zero := 0
		c.Lanes = &zero
		lanes = append(lanes, txt("None of its lanes is running now, so there is nothing more to stop."))
	default:
		label := "Stop It and Its Lanes"
		if n.Running > 0 || n.Complete {
			running := n.Running
			c.Lanes, c.LanesAtLeast = &running, !n.Complete
			label = fmt.Sprintf("Stop It and Its %d %s", running, map[bool]string{true: "Lane", false: "Lanes"}[running == 1])
			if !n.Complete {
				label = fmt.Sprintf("Stop It and Its %d or More Lanes", running)
			}
		}
		c.Options = append(c.Options, stopOption{Label: label, Lanes: true})
		lanes = append(lanes, txt(lanesLine(n)), txt("Stopping its lanes too reaches 3 levels down and 50 threads in all, leaves another loop's lanes to it, and sends a lane nothing but a stop."))
	}
	if n.Queued > 0 {
		noun := map[bool]string{true: "Message", false: "Messages"}[n.Queued == 1]
		c.Options = append(c.Options, stopOption{Label: fmt.Sprintf("Stop It, Its Lanes and Their %d Queued %s", n.Queued, noun), Lanes: true, DropQueued: true})
		lanes = append(lanes, txt(fmt.Sprintf("%d message(s) are queued in lanes that have not started. Stopping the lanes keeps them, and BB may run them.", n.Queued)),
			txt("The last choice deletes those messages. What was written in them is not kept anywhere."))
	}
	return c, replaceStopLines(lines, true, lanes)
}

const (
	stopTurnEnds        = "Its configuration changed. Confirming ends the turn that is running now, from looptender's own records and without using the file. The stop is saved and nothing more is sent."
	stopTurnEnded       = "Its configuration changed. The stop is saved and nothing more is sent. The turn that was running was ended with its process group, from looptender's own records and without using the file."
	stopTurnAsked       = "Its configuration changed. The stop is saved and nothing more is sent. The turn that was running was asked to end, from looptender's own records and without using the file, but looptender did not see it end."
	stopChangedLine     = "Its configuration changed or its record cannot be read, so looptender does not end a running turn from it. The stop is saved and nothing more is sent."
	stopChangedEndIt    = "To end a running turn, stop it where it runs, for example in BB."
	stopChangedMove     = "A check carries out the saved stop once your own copy of the file is back, or once you have moved the configuration (looptender status prints the command when it has to be moved) and started the loop from the copy."
	stopChangedEarlier  = "A supervisor started before the change still has the earlier configuration and may end the turn at its next check."
	stopChangedLanes    = "Its lanes are not stopped now: they keep running until a check carries out the saved stop, because its configuration changed or its record cannot be read."
	stopChangedOption   = "Stop It and Its Lanes saves the request for its lanes too, but they keep running until a check carries out the saved stop, because its configuration changed or its record cannot be read."
	stopChangedNotAsked = "How many of its lanes are running was not asked, for the same reason."
	stopTargetLine      = "Its configuration names another conversation than the one the loop was moved to, so no check ends a running turn while it does. The stop is saved and nothing more is sent."
	stopTargetEndIt     = "A turn that is running goes on, and so do its lanes: stop them where they run, for example in BB."
	targetChangedReason = "target_changed"
)

var errTargetChanged = errors.New("its configuration names another conversation than the one the loop was moved to, so nothing was stopped")

func stopChoicesUnread(cfg *config.Config, lines []dockText) (*stopChoices, []dockText) {
	out := make([]dockText, 0, len(lines)+3)
	for _, l := range lines {
		if strings.HasPrefix(l.render(time.Time{}), stopNextCheckLine) {
			if recordedTurnRuns(cfg) {
				out = append(out, txt(stopTurnEnds), txt(stopChangedMove))
			} else {
				out = append(out, txt(stopChangedLine), txt(stopChangedEndIt), txt(stopChangedMove))
			}
			continue
		}
		out = append(out, l)
	}
	if agent := activeAgent(cfg); agent.BB == nil {
		return nil, out
	}
	c := &stopChoices{Options: []stopOption{{Label: "Stop the Conversation"}, {Label: "Stop It and Its Lanes", Lanes: true}}}
	return c, replaceStopLines(out, false, []dockText{txt(stopChangedOption), txt(stopChangedNotAsked)})
}

func replaceNextCheck(lines []dockText) []dockText {
	var out []dockText
	for _, l := range lines {
		if strings.HasPrefix(l.render(time.Time{}), stopNextCheckLine) {
			out = append(out, txt(stopTargetLine), txt(stopTargetEndIt))
			continue
		}
		out = append(out, l)
	}
	return out
}

const (
	stopNextCheckLine = "The loop's next check carries out the stop"
	stopOnlyLine      = "This stops the conversation only"
)

func replaceStopLines(lines []dockText, immediately bool, lanes []dockText) []dockText {
	out := make([]dockText, 0, len(lines)+len(lanes))
	for _, l := range lines {
		switch plain := l.render(time.Time{}); {
		case immediately && strings.HasPrefix(plain, stopNextCheckLine):
			out = append(out, txt("The stop is carried out when you confirm, as a check does it; this review cannot confirm that the session stopped."),
				txt("If a check of this loop is running then, that check or the next one does it."))
		case strings.HasPrefix(plain, stopOnlyLine):
			out = append(out, lanes...)
			lanes = nil
		default:
			out = append(out, l)
		}
	}
	return append(out, lanes...)
}

func lanesLine(n supervise.LaneCount) string {
	what := fmt.Sprintf("%d of its lanes are running now", n.Running)
	if n.Running == 1 {
		what = "1 of its lanes is running now"
	}
	switch {
	case !n.Complete && n.Running == 0:
		what = "Its lanes could not all be read now"
	case !n.Complete:
		what = fmt.Sprintf("At least %d of its lanes are running now", n.Running)
	}
	return what + "."
}

func (c *stopChoices) offers(o holdOptions) bool {
	if !o.Lanes && !o.Now && !o.DropQueued {
		return true
	}
	if c == nil || (o.Now && !c.Immediately) {
		return false
	}
	for _, opt := range c.Options {
		if opt.Lanes == o.Lanes && opt.DropQueued == o.DropQueued {
			return true
		}
	}
	return false
}
