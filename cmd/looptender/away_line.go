package main

import (
	"errors"
	"flag"
	"fmt"
	"slices"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
)

func awayLineCommand(e env, args []string) int {
	if len(args) > 0 && args[0] == "--hook" {
		return awayLineHook(e, args)
	}
	fs := flag.NewFlagSet("away line", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	cfgPath := fs.String("c", "", configFlagHelp("the loop's configuration file"))
	from := fs.String("from", "", "who started this turn: person, agent or looptender")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || (*from != "" && !slices.Contains(away.TurnStarters, *from)) {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		e.errf("%s", awayUsage)
		return exitUsage
	}
	if !configDefault(e, "away line", fs, cfgPath) {
		return exitUsage
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprint(e.stdout, away.TurnText(nil, true, away.TurnLoop{}, *from, awayNow().UTC()))
		e.errf("away line: the loop's configuration could not be read, so what covers it is unknown")
		return exitFailed
	}
	fmt.Fprint(e.stdout, awayTurnText(cfg.Loop, *from))
	return exitOK
}

func awayTurnText(loop config.Loop, from string) string {
	_, _, key := awayProjectOf(loop)
	about := away.TurnLoop{Name: loop.Name, ProjectKey: key, ProjectUnknown: key == "" && len(loop.Progress.Repositories) > 0}
	now := awayNow().UTC()
	dir, err := awayDir()
	if err != nil {
		return away.TurnText(nil, true, about, from, now)
	}
	r, err := away.Load(dir)
	return away.TurnText(r, err != nil, about, from, now)
}
