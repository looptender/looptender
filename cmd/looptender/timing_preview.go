package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/timing"
)

const timingHelp = `usage: looptender timing preview [-c CONFIG] [--since 168h] [--json]

preview  what usage-aware timing would have done over the period, from the
         recorded readings of the first route's account only, with the
         settings in loop.timing (enabled or not). It runs no probe and
         writes nothing.
`

// timingPreviewOut is the preview as JSON.
type timingPreviewOut struct {
	CantTell string              `json:"cantTell,omitempty"`
	From     *time.Time          `json:"from,omitempty"`
	To       time.Time           `json:"to"`
	Moves    []timingPreviewMove `json:"moves"`
	Gaps     []timing.PreviewGap `json:"gaps,omitempty"`
	End      string              `json:"end"`
	Now      *timingWould        `json:"now,omitempty"`
	Lines    []string            `json:"lines"`
}

type timingPreviewMove struct {
	At       time.Time  `json:"at"`
	From     string     `json:"from"`
	Action   string     `json:"action"`
	To       string     `json:"to"`
	Rule     string     `json:"rule"`
	Reason   string     `json:"reason"`
	Window   string     `json:"window,omitempty"`
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
	Until    *time.Time `json:"until,omitempty"`
	Unknown  []string   `json:"unknown,omitempty"`
	Text     string     `json:"text"`
}

// timingPreviewCommand is looptender timing preview; timingCommand sends it
// here with args starting at "preview".
func timingPreviewCommand(e env, args []string) int {
	if len(args) == 0 || args[0] != "preview" {
		if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
			fmt.Fprint(e.stdout, timingHelp)
			return exitOK
		}
		fmt.Fprint(e.stderr, timingHelp)
		return exitUsage
	}
	fs := flag.NewFlagSet("timing preview", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	path := fs.String("c", "", configFlagHelp("loop configuration"))
	since := fs.Duration("since", 7*24*time.Hour, "how far back to replay")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(e.stdout, timingHelp)
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("timing preview: invalid arguments; see timing --help")
		return exitUsage
	}
	if fs.NArg() != 0 || *since <= 0 {
		e.errf("timing preview: --since takes a positive duration; no positional arguments")
		return exitUsage
	}
	if !configDefault(e, "timing preview", fs, path) {
		return exitUsage
	}
	cfg, err := config.Load(*path)
	if err != nil {
		e.errf("timing preview: %v", err)
		return exitUsage
	}
	reg, err := health.Load(cfg.Loop.StateDir)
	if err != nil {
		e.errf("timing preview: the usage readings could not be read: %v", err)
		return 1
	}
	now := time.Now().UTC()
	out := timingPreviewOf(cfg, reg, now, *since)
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(out) != nil {
			return 1
		}
		return exitOK
	}
	for _, l := range out.Lines {
		fmt.Fprintln(e.stdout, l)
	}
	return exitOK
}

// timingPreviewOf replays timing's decision over the first route's recorded
// readings, as if the loop had been on its first route with timing on. It
// reads the records it is given and nothing else.
func timingPreviewOf(cfg *config.Config, reg *health.Registry, now time.Time, since time.Duration) timingPreviewOut {
	in := timing.FromRecords(cfg, state.File{}, reg, now)
	p := timing.Preview(timing.PreviewInput{Timing: in.Timing, ProbeTTL: in.ProbeTTL, History: in.History,
		Since: now.Add(-since), Now: now, Every: cfg.Loop.Daemon.Interval.Duration})
	when := func(t time.Time) string { return t.UTC().Format("Mon 2006-01-02 15:04Z") }
	out := timingPreviewOut{CantTell: p.CantTell, To: p.To, Moves: []timingPreviewMove{}, Gaps: p.Gaps, End: p.End, Lines: p.Lines(when, usageSpan)}
	if p.CantTell != "" {
		return out
	}
	from := p.From
	out.From = &from
	for _, m := range p.Moves {
		d := m.Decision
		out.Moves = append(out.Moves, timingPreviewMove{At: m.At, From: m.From, Action: d.Action, To: d.To, Rule: d.Rule, Reason: d.Reason,
			Window: d.Window, ResetsAt: d.ResetsAt, Until: m.Until, Unknown: m.Unknown, Text: d.Text(usageSpan)})
	}
	d := p.Last
	out.Now = &timingWould{Action: d.Action, To: d.To, Rule: d.Rule, Reason: d.Reason, Window: d.Window, ResetsAt: d.ResetsAt, Text: d.Text(usageSpan)}
	return out
}
