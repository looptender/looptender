package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"text/tabwriter"
	"time"
)

const namesUsage = `usage:
  looptender names [--archived] [--json]
  looptender names rename LOOP --from CURRENT --to PROPOSED
  looptender names undo LOOP --from CURRENT`

var errNamesNotPerson = errors.New("renaming a loop from the list is a person's action: it is accepted only from an ordinary terminal outside BB, with no BB thread identity, no loop supervisor marker and no agent session among its parent processes")

func namesCommand(e env, args []string, now time.Time) int {
	if len(args) > 0 && (args[0] == "rename" || args[0] == "undo") {
		return namesChange(e, args[0], args[1:], now)
	}
	fs := flag.NewFlagSet("names", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	archived := fs.Bool("archived", false, "include archived loops")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		e.errf("%s", namesUsage)
		return exitUsage
	}
	list, err := nameTidyRows("", *archived)
	if err != nil {
		e.errf("names: the loop list cannot be read: %v", err)
		return exitFailed
	}
	if *asJSON {
		_ = json.NewEncoder(e.stdout).Encode(list)
		return exitOK
	}
	if len(list.Rows) == 0 {
		fmt.Fprintln(e.stdout, "No coordinator's name would change.")
	} else {
		w := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "LOOP\tSHOWN NOW\tPROPOSED\tNAME CAME FROM\tUNDO")
		for _, r := range list.Rows {
			proposed, undo := r.Proposed, ""
			if proposed == "" {
				proposed = "(unchanged)"
			}
			if r.Undo != "" {
				undo = "back to " + r.Undo
			}
			origin := r.Origin
			if r.Archived {
				origin += ", archived"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.Loop, r.Current, proposed, origin, undo)
		}
		_ = w.Flush()
	}
	if list.ArchivedLeftOut > 0 {
		fmt.Fprintf(e.stdout, "%d archived loop(s) left out; --archived shows them.\n", list.ArchivedLeftOut)
	}
	if list.UnreadableLoops > 0 {
		fmt.Fprintf(e.stdout, "%d loop(s) could not be read and are not listed.\n", list.UnreadableLoops)
	}
	return exitOK
}

func namesChange(e env, sub string, args []string, now time.Time) int {
	if len(args) == 0 {
		e.errf("%s", namesUsage)
		return exitUsage
	}
	key := args[0]
	fs := flag.NewFlagSet("names "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	from := fs.String("from", "", "the name shown now, as the list printed it")
	to := fs.String("to", "", "the proposed name, as the list printed it")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 || *from == "" || (sub == "rename") != (*to != "") {
		e.errf("%s", namesUsage)
		return exitUsage
	}
	if !namesByPerson() {
		e.errf("names %s refused, nothing changed: %v", sub, errNamesNotPerson)
		return exitFailed
	}
	var row nameTidyRow
	var err error
	if sub == "rename" {
		row, err = nameTidyRename("", key, *from, *to, now)
	} else {
		row, err = nameTidyUndo("", key, *from)
	}
	if err != nil {
		e.errf("names %s: %v", sub, err)
		return exitFailed
	}
	if sub == "rename" {
		fmt.Fprintf(e.stdout, "Loop %s is shown as %q from its next read; it was %q. Its loop name, ID, BB thread and title are unchanged, and nothing was sent to it. To undo: looptender names undo %s --from %q\n", row.Loop, *to, row.Current, row.Loop, *to)
	} else {
		fmt.Fprintf(e.stdout, "Loop %s is shown as %q again from its next read. Nothing was sent to it.\n", row.Loop, row.Undo)
	}
	return exitOK
}

var namesByPerson = func() bool {
	return enrollByPerson() && !peerChainAgent(messagesChain, os.Getpid(), os.Getuid())
}
