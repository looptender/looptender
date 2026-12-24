package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"
)

type buildListOut struct {
	SchemaVersion int          `json:"schemaVersion"`
	ReadAt        time.Time    `json:"readAt"`
	Registry      string       `json:"registry"`
	Complete      bool         `json:"complete"`
	Omitted       int          `json:"omitted"`
	Builds        dockVersions `json:"builds"`
}

var buildListWords = strings.NewReplacer("This panel", "This command", "this panel", "this command")

func buildListOf(r dockReport) buildListOut {
	out := buildListOut{SchemaVersion: 1, ReadAt: r.ReadAt, Registry: r.Registry.Availability, Complete: r.Complete, Omitted: r.Registry.Omitted}
	if r.Versions == nil {
		out.Complete = false
		out.Builds = dockVersions{Rows: []dockVersionRow{}, Unrecorded: []dockVersionLoop{}, Clients: "unavailable"}
		return out
	}
	v := *r.Versions
	v.Lede = buildListWords.Replace(v.Lede)
	if v.Reference == "this_panel" {
		v.Reference = "this_command"
	}
	rows := make([]dockVersionRow, len(v.Rows))
	for i, row := range v.Rows {
		if row.Kind == "panel" {
			row.Kind, row.Title = "command", "This command"
			if row.Update != "" {
				row.Update = "Run this command with the newest build."
			}
		}
		row.Text = buildListWords.Replace(row.Text)
		row.Update = buildListWords.Replace(row.Update)
		rows[i] = row
	}
	v.Rows = rows
	out.Builds = v
	return out
}

func buildListCommand(e env, args []string) int {
	fs := flag.NewFlagSet("build list", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	directory := fs.String("directory", "", "private registry directory")
	panelDir := fs.String("panel-directory", "", "private directory holding the BB plugin's and the menu's reports")
	offline := fs.Bool("offline", false, "read saved records without asking a running daemon")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, buildUsage)
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("build list: %s", buildUsage)
		return exitUsage
	}
	if fs.NArg() != 0 {
		e.errf("build list: %s", buildUsage)
		return exitUsage
	}
	if _, err := registryDirectory(*directory); err != nil {
		e.errf("build list: registry directory unavailable")
		return exitUsage
	}
	reader := &dockReader{ctx: e.ctx, directory: *directory, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: buildInspectDaemon, versions: true, panelDir: *panelDir, accountsDir: panelAccountsDir, routerOffline: true}
	if *offline {
		reader.query = func(ctx context.Context, dir, current string, _ bool) daemonStatus {
			return buildInspectDaemon(ctx, dir, current, true)
		}
	}
	ctx, cancel := context.WithTimeout(e.ctx, dockReadTimeout)
	defer cancel()
	out := buildListOf(reader.read(ctx, false))
	if e.ctx.Err() != nil {
		e.errf("build list: cancelled")
		return exitFailed
	}
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(out) != nil {
			return exitFailed
		}
	} else {
		printBuildList(e.stdout, out)
	}
	if out.Registry != "available" {
		return exitFailed
	}
	return exitOK
}

func printBuildList(to io.Writer, out buildListOut) {
	w := bufio.NewWriter(to)
	defer w.Flush()
	if out.Registry != "available" {
		fmt.Fprintln(w, "The registry could not be read, so no loop is listed.")
	}
	v := out.Builds
	if v.Summary != "" && out.Registry == "available" {
		fmt.Fprintln(w, v.Summary+".")
	}
	for _, row := range v.Rows {
		fmt.Fprintf(w, "%s: %s\n", row.Title, row.Text)
		if row.Seen != "" {
			fmt.Fprintln(w, "  "+row.Seen)
		}
		if row.Update != "" {
			fmt.Fprintln(w, "  "+row.Update)
		}
	}
	if len(v.Unrecorded) > 0 {
		names := make([]string, len(v.Unrecorded))
		for i, l := range v.Unrecorded {
			names[i] = l.Name
		}
		fmt.Fprintf(w, "No build recorded for the last check of: %s.\n", strings.Join(names, ", "))
	}
	if v.Clients == "unavailable" {
		fmt.Fprintln(w, "The reports of the BB plugin and the macOS menu could not be read.")
	}
	if out.Omitted > 0 {
		fmt.Fprintf(w, "%s not shown.\n", dockPlural(out.Omitted, "more loop", "more loops"))
	}
	if !out.Complete && out.Registry == "available" {
		fmt.Fprintln(w, "Not every loop was read, so this list may be incomplete.")
	}
}
