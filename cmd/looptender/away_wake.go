package main

import (
	"errors"
	"flag"
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/prompt"
)

func init() { prompt.AwayWakeLine, prompt.AwaySince = awayWakeLine, awaySince }

func awayWakeLine(loop config.Loop) string {
	line, _ := awayLineOf(loop)
	return line
}

func awaySince(loop config.Loop) time.Time {
	_, since := awayLineOf(loop)
	return since
}

func awayLineOf(loop config.Loop) (string, time.Time) {
	dir, err := awayDir()
	if err != nil {
		return "", time.Time{}
	}
	r, err := away.Load(dir)
	if err != nil || r == nil {
		return "", time.Time{}
	}
	_, _, key := awayProjectOf(loop)
	line := away.WakeLine(*r, key, loop.Name, awayNow().UTC())
	if line == "" {
		return "", time.Time{}
	}
	return line, r.Since
}

func awayLowerCommand(e env, args []string) int {
	fs := flag.NewFlagSet("away lower", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	level := fs.String("level", "", "the lower level: quiet")
	asJSON := fs.Bool("json", false, "print the away record as JSON")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *level == "" {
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
		next, err := away.Lower(cur, *level, by, now)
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
	fmt.Fprintf(e.stdout, "still away: %s is now at %s until %s\n", r.ID, r.Level, awayEndText(*r))
	fmt.Fprintln(e.stdout, away.Meaning(r.Level))
	return exitOK
}
