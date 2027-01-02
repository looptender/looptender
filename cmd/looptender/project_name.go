package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/projectnames"
	"github.com/looptender/looptender/internal/userdir"
)

const projectNameUsage = "usage: looptender project name show [--project DIR] [--json]\n       looptender project name set --name NAME [--project DIR]\n       looptender project name forget [--project DIR]"

func productionProjectNamesDir() (string, error) {
	base, err := userdir.StateHome()
	if err != nil {
		return "", err
	}
	canon, err := canonicalFuturePath(base)
	if err != nil {
		return "", err
	}
	return filepath.Join(canon, userdir.DirName(), "projects"), nil
}

var (
	projectNamesDir = productionProjectNamesDir
	projectNamesNow = time.Now
)

func rememberedProjectName(project string) string {
	dir, err := projectNamesDir()
	if err != nil {
		return ""
	}
	e, ok, err := projectnames.Get(dir, project)
	if err != nil || !ok {
		return ""
	}
	return e.Name
}

func projectNameProblem(err error) string {
	switch {
	case errors.Is(err, projectnames.ErrProject):
		return "the project must be an existing folder; nothing written"
	case errors.Is(err, projectnames.ErrPathText):
		return "a folder whose path is not valid UTF-8 cannot be given a name; nothing written"
	case errors.Is(err, projectnames.ErrName):
		return "a project name needs printable text of at most 80 characters; nothing written"
	case errors.Is(err, projectnames.ErrCheckout):
		return "Looptender's state folder is inside a Git checkout, and project names are kept only outside one; nothing written"
	case errors.Is(err, projectnames.ErrFull):
		return "the project names record is full; forget a folder's name first; nothing written"
	case errors.Is(err, projectnames.ErrBusy):
		return "another change to project names is in progress; try again; nothing written"
	default:
		return "the project names record cannot be read or written; check its folder; nothing written"
	}
}

func projectNameCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf("%s", projectNameUsage)
		return exitUsage
	}
	fl := flag.NewFlagSet("project name "+args[0], flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	project := fl.String("project", "", "project folder (defaults to working directory)")
	name := fl.String("name", "", "the project's name, as a person spells it")
	asJSON := fl.Bool("json", false, "machine-readable JSON report")
	if err := fl.Parse(args[1:]); err != nil || fl.NArg() != 0 {
		e.errf("%s", projectNameUsage)
		return exitUsage
	}
	visited := map[string]bool{}
	fl.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	dir := *project
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			e.errf("project name %s: the working directory cannot be read", args[0])
			return exitFailed
		}
		dir = wd
	}
	store, err := projectNamesDir()
	if err != nil {
		e.errf("project name %s: %s", args[0], projectNameProblem(err))
		return exitFailed
	}
	switch args[0] {
	case "show":
		if visited["name"] {
			e.errf("%s", projectNameUsage)
			return exitUsage
		}
		entry, ok, err := projectnames.Get(store, dir)
		if err != nil {
			e.errf("project name show: %s", projectNameProblem(err))
			return exitFailed
		}
		if *asJSON {
			out := struct {
				SchemaVersion int     `json:"schemaVersion"`
				Name          *string `json:"name"`
				At            string  `json:"at,omitempty"`
			}{SchemaVersion: 1}
			if ok {
				out.Name, out.At = &entry.Name, entry.At.Format(time.RFC3339)
			}
			if json.NewEncoder(e.stdout).Encode(out) != nil {
				return exitFailed
			}
			return exitOK
		}
		if !ok {
			fmt.Fprintln(e.stdout, "No name is kept for this folder. Names are proposed from the folder until a person sets one with looptender project name set.")
			return exitOK
		}
		fmt.Fprintf(e.stdout, "Name kept for this folder: %s (set %s).\n", entry.Name, entry.At.Format(time.RFC3339))
		return exitOK
	case "set":
		if !visited["name"] || *asJSON {
			e.errf("%s", projectNameUsage)
			return exitUsage
		}
		if err := projectnames.Set(store, dir, *name, projectNamesNow()); err != nil {
			e.errf("project name set: %s", projectNameProblem(err))
			return exitFailed
		}
		clean, _ := projectnames.CleanName(*name)
		fmt.Fprintf(e.stdout, "This folder's name is now %s. It stays on this device; a moved or renamed folder asks again.\n", clean)
		return exitOK
	case "forget":
		if visited["name"] || *asJSON {
			e.errf("%s", projectNameUsage)
			return exitUsage
		}
		removed, err := projectnames.Forget(store, dir)
		if err != nil {
			e.errf("project name forget: %s", projectNameProblem(err))
			return exitFailed
		}
		if removed {
			fmt.Fprintln(e.stdout, "The kept name for this folder was removed.")
		} else {
			fmt.Fprintln(e.stdout, "No name was kept for this folder; nothing changed.")
		}
		return exitOK
	}
	e.errf("%s", projectNameUsage)
	return exitUsage
}
