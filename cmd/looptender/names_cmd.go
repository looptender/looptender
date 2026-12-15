package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/looptender/looptender/internal/state"
	"io"
	"text/tabwriter"
	"time"
)

const namesUsage = `usage:
  looptender names [--archived] [--json]
  looptender names rename LOOP --from CURRENT --to PROPOSED
  looptender names undo KEY --rename RENAME_ID`

var errNamesNotPerson = errors.New("renaming a loop from the list is a person's action: it is accepted only on macOS and Linux, from an ordinary terminal outside BB, with no BB thread identity, no loop supervisor marker and no agent session among its parent processes. On other systems Looptender cannot tell a person's terminal from an agent's, so it refuses")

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
	var offered, blocked []nameTidyRow
	for _, r := range list.Rows {
		if r.Blocked != "" {
			blocked = append(blocked, r)
		} else {
			offered = append(offered, r)
		}
	}
	if len(offered) == 0 {
		fmt.Fprintln(e.stdout, "No coordinator's name would change.")
	} else {
		w := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "KEY\tLOOP\tSHOWN NOW\tPROPOSED\tNAME CAME FROM\tUNDO")
		for _, r := range offered {
			proposed, undo := r.Proposed, ""
			if proposed == "" {
				proposed = "(unchanged)"
			}
			if r.Undo != "" {
				undo = "back to " + r.Undo + " (--rename " + r.RenameID + ")"
			}
			origin := r.Origin
			if r.Archived {
				origin += ", archived"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", r.Key, r.Loop, r.Current, proposed, origin, undo)
		}
		_ = w.Flush()
	}
	if len(blocked) > 0 {
		fmt.Fprintln(e.stdout, "\nCan't propose a name:")
		w := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
		for _, r := range blocked {
			undo := ""
			if r.Undo != "" {
				undo = "\tundo: back to " + r.Undo + " (--rename " + r.RenameID + ")"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s%s\n", r.Key, r.Loop, r.Current, r.Blocked, undo)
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
	rename := fs.String("rename", "", "the rename to undo, as the list printed it")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		e.errf("%s", namesUsage)
		return exitUsage
	}
	if (sub == "rename" && (*from == "" || *to == "" || *rename != "")) || (sub == "undo" && (*rename == "" || *from != "" || *to != "")) {
		e.errf("%s", namesUsage)
		return exitUsage
	}
	if !namesByPerson() {
		e.errf("names %s refused, nothing changed: %v", sub, errNamesNotPerson)
		return exitFailed
	}
	if sub == "rename" {
		row, shown, err := nameTidyRename("", key, *from, *to, now)
		if err != nil {
			e.errf("names rename: %v", err)
			return exitFailed
		}
		fmt.Fprintf(e.stdout, "Loop %s is shown as %q from its next read; it was %q. Its loop name, ID, BB thread and title are unchanged, and nothing was sent to it.\n", row.Loop, shown, row.Current)
		if panelKeyPattern.MatchString(row.Key) && state.ValidRenameID(row.RenameID) {
			fmt.Fprintf(e.stdout, "To undo: looptender names undo %s --rename %s\n", row.Key, row.RenameID)
		}
		return exitOK
	}
	row, shown, err := nameTidyUndo("", key, *rename)
	if err != nil {
		e.errf("names undo: %v", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "Loop %s is shown as %q again from its next read. Nothing was sent to it.\n", row.Loop, shown)
	return exitOK
}
