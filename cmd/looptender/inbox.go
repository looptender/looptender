package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/looptender/looptender/internal/inbox"
)

type inboxOutput struct {
	SchemaVersion int          `json:"schemaVersion"`
	Items         []inbox.Item `json:"items"`
}

// inboxCommand lists cross-loop deduplicated inbox notices read-only from the
// user state directory. Never mutates loops or starts supervision.
func inboxCommand(e env, args []string) int {
	sub := ""
	rest := args
	if len(args) > 0 && args[0] == "list" {
		sub = "list"
		rest = args[1:]
	} else if len(args) > 0 && len(args[0]) > 0 && args[0][0] != '-' {
		e.errf("usage: looptender inbox [list] [--all] [--json]")
		return exitUsage
	}
	_ = sub
	fs := flag.NewFlagSet("inbox", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	includeAll := fs.Bool("all", false, "include cleared notices")
	asJSON := fs.Bool("json", false, "machine-readable result")
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("usage: looptender inbox [list] [--all] [--json]")
		return exitUsage
	}
	if fs.NArg() != 0 {
		e.errf("usage: looptender inbox [list] [--all] [--json]")
		return exitUsage
	}
	dir, err := inbox.Dir()
	if err != nil {
		e.errf("inbox: user state directory unavailable")
		return exitFailed
	}
	items, err := inbox.List(dir, *includeAll)
	if err != nil {
		e.errf("inbox: %v", err)
		return exitFailed
	}
	if items == nil {
		items = []inbox.Item{}
	}
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(inboxOutput{SchemaVersion: 1, Items: items}) != nil {
			return exitFailed
		}
		return exitOK
	}
	if len(items) == 0 {
		if *includeAll {
			fmt.Fprintln(e.stdout, "No cross-loop inbox notices recorded.")
		} else {
			fmt.Fprintln(e.stdout, "No active cross-loop inbox notices.")
		}
		return exitOK
	}
	for _, it := range items {
		stateLabel := "open"
		if it.Cleared {
			stateLabel = "cleared"
		}
		fmt.Fprintf(e.stdout, "[%s/%s] %s (%s): %s (by %s)\n", it.Severity, stateLabel, it.SubjectLoop, it.At.UTC().Format(time.RFC3339), it.Summary, it.SourceLoop)
	}
	return exitOK
}
