package main

import (
	"errors"
	"flag"
	"fmt"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/prompt"
)

func init() { prompt.AwayWakeLine = awayWakeLine }

func awayWakeLine(loop config.Loop) string {
	dir, err := awayDir()
	if err != nil {
		return ""
	}
	r, err := away.Load(dir)
	if err != nil || r == nil {
		return ""
	}
	_, _, key := awayProjectOf(loop)
	return away.WakeLine(*r, key, loop.Name, awayNow().UTC())
}

func awayLowerCommand(e env, args []string) int {
	fs := flag.NewFlagSet("away lower", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	level := fs.String("level", "", "the lower level: quiet or routine")
	drop := fs.String("drop-extra", "", "take back one extra; taking back the last leaves routine")
	asJSON := fs.Bool("json", false, "print the away record as JSON")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || (*level == "") == (*drop == "") {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		e.errf("%s", awayUsage)
		return exitUsage
	}
	dir, err := awayDir()
	if err != nil {
		e.errf("away lower: %v", err)
		return exitFailed
	}
	now := awayNow().UTC()
	by := away.ByAgent
	if awayByPerson() {
		by = away.ByPerson
	}
	r, err := away.Update(dir, func(cur *away.Record, unreadable bool) (away.Change, error) {
		if unreadable {
			return away.Change{}, away.ErrUnreadable
		}
		next, err := away.DropExtra(cur, *drop, by, now)
		if *level != "" {
			next, err = away.Lower(cur, *level, by, now)
		}
		return away.Change{Next: &next}, err
	})
	if err != nil {
		e.errf("away lower: %v; nothing changed", err)
		return exitFailed
	}
	if *asJSON {
		return awayPrintJSON(e, struct {
			Away away.Record `json:"away"`
		}{*r})
	}
	fmt.Fprintf(e.stdout, "still away: %s is now at %s until %s\n", r.ID, awayLevelText(*r), awayEndText(*r))
	fmt.Fprintln(e.stdout, away.Meaning(r.Level, r.Extras...))
	return exitOK
}
