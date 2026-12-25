package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/cortexpack"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	cortexPackUsage    = "usage: looptender cortex pack preview [--project DIR] [--take ID,ID] [--private] [--json]\n       looptender cortex pack apply [--project DIR] [--take ID,ID] [--private] [--json]"
	cortexPackMaxBytes = 1 << 20
	cortexPackFilePerm = 0o644
)

var (
	cortexPackStdin io.Reader = os.Stdin
	cortexPackTTY             = func() bool { return isTerminal(os.Stdin) }
)

var errCortexPackStopped = errors.New("stopped")

type cortexPackEntryView struct {
	ID        string `json:"id"`
	Rule      string `json:"rule"`
	Suggested bool   `json:"suggested"`
	Taken     bool   `json:"taken"`
}

type cortexPackView struct {
	Operation string                `json:"operation"`
	Outcome   string                `json:"outcome"`
	Pack      string                `json:"pack"`
	Version   int                   `json:"version"`
	Digest    string                `json:"digest"`
	Source    string                `json:"source"`
	Project   string                `json:"project"`
	File      string                `json:"file"`
	NewFile   bool                  `json:"newFile"`
	Entries   []cortexPackEntryView `json:"entries"`
	Added     []string              `json:"added"`
	Diff      []string              `json:"diff"`
}

func cortexPackCommand(e env, args []string) int {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Fprintln(e.stdout, cortexPackUsage)
		return exitOK
	}
	if len(args) == 0 || (args[0] != "preview" && args[0] != "apply") {
		e.errf("%s", cortexPackUsage)
		return exitUsage
	}
	sub := args[0]
	name := "cortex pack " + sub
	fl := flag.NewFlagSet(name, flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	project := fl.String("project", "", "a directory in the project's Git working tree (default: the working directory)")
	take := fl.String("take", "", "the entries to take, by ID, separated by commas")
	private := fl.Bool("private", false, "show the project's full path")
	asJSON := fl.Bool("json", false, "print the result as JSON")
	if err := fl.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, cortexPackUsage)
			return exitOK
		}
		return cortexPackFail(e, name, *asJSON, errors.New("invalid_arguments"))
	}
	named := false
	fl.Visit(func(f *flag.Flag) { named = named || f.Name == "take" })
	ids := cortexPackIDs(*take)
	if fl.NArg() != 0 || (named && len(ids) == 0) {
		return cortexPackFail(e, name, *asJSON, errors.New("invalid_arguments"))
	}
	if sub == "apply" && !named && (*asJSON || !cortexPackTTY()) {
		return cortexPackFail(e, name, *asJSON, errors.New("choice_required"))
	}
	root, err := cortexPackRoot(*project)
	if err != nil {
		return cortexPackFail(e, name, *asJSON, err)
	}
	before, exists, err := cortexPackRead(root)
	if err != nil {
		return cortexPackFail(e, name, *asJSON, err)
	}
	current, err := cortexpack.Plan(before, nil)
	if err != nil {
		return cortexPackFail(e, name, *asJSON, err)
	}
	view := cortexPackView{
		Operation: name, Outcome: "preview", Pack: cortexpack.Name, Version: cortexpack.Version, Digest: cortexpack.Digest(),
		Source: cortexpack.Source, Project: filepath.Base(root), File: cortexpack.File, NewFile: !exists, Added: []string{}, Diff: []string{},
	}
	if *private {
		view.Project = root
	}
	for _, entry := range cortexpack.Entries() {
		view.Entries = append(view.Entries, cortexPackEntryView{ID: entry.ID, Rule: entry.Rule, Suggested: entry.Suggested, Taken: slices.Contains(current.Already, entry.ID)})
	}
	if !*asJSON {
		cortexPackPrintEntries(e.stdout, view)
	}
	if sub == "preview" && !named {
		for _, entry := range view.Entries {
			if entry.Suggested {
				ids = append(ids, entry.ID)
			}
		}
	}
	answers := bufio.NewReader(cortexPackStdin)
	if sub == "apply" && !named {
		if ids, err = cortexPackChoose(e.ctx, e.stdout, answers, view.Entries); err != nil {
			return cortexPackFail(e, name, false, err)
		}
	}
	change, err := cortexpack.Plan(before, ids)
	if err != nil {
		return cortexPackFail(e, name, *asJSON, err)
	}
	view.Added, view.Diff = append(view.Added, change.Added...), append(view.Diff, change.Diff...)
	if len(change.Added) == 0 {
		view.Outcome = "unchanged"
		return cortexPackFinish(e, view, *asJSON, "Nothing to add; "+view.File+" is unchanged.")
	}
	if !*asJSON {
		cortexPackPrintDiff(e.stdout, view)
	}
	if sub == "preview" {
		return cortexPackFinish(e, view, *asJSON, "Preview only; nothing was written. To choose entries: looptender cortex pack apply, or add --take ID,ID.")
	}
	if !named {
		yes, err := cortexPackAsk(e.ctx, e.stdout, answers, "Write this to "+view.File+"?", false)
		if err == nil && !yes {
			err = errCortexPackStopped
		}
		if err != nil {
			return cortexPackFail(e, name, false, err)
		}
	}
	if err := cortexPackWrite(root, exists, change); err != nil {
		return cortexPackFail(e, name, *asJSON, err)
	}
	view.Outcome = "written"
	return cortexPackFinish(e, view, *asJSON, "Wrote "+view.File+". Nothing was committed; review the change and commit it yourself.")
}

func cortexPackIDs(raw string) []string {
	var ids []string
	for _, id := range strings.Split(raw, ",") {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

func cortexPackRoot(project string) (string, error) {
	dir, err := resolveCortexRepoPath(project)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", errors.New("file_read_refused")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("not_a_working_tree")
		}
		dir = parent
	}
}

func cortexPackRead(root string) ([]byte, bool, error) {
	path := filepath.Join(root, cortexpack.File)
	named, err := snapshot.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errors.New("file_read_refused")
	}
	if !named.Mode().IsRegular() {
		return nil, false, errors.New("not_a_regular_file")
	}
	f, err := openMigrateNoFollow(path)
	if err != nil {
		return nil, false, errors.New("file_read_refused")
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(named, opened) {
		return nil, false, errors.New("file_changed")
	}
	data, err := io.ReadAll(io.LimitReader(f, cortexPackMaxBytes+1))
	if err != nil {
		return nil, false, errors.New("file_read_refused")
	}
	if len(data) > cortexPackMaxBytes {
		return nil, false, errors.New("file_too_large")
	}
	return data, true, nil
}

func cortexPackWrite(root string, existed bool, change cortexpack.Change) error {
	return cortexLockedWrite(root, []*cortexWriteOp{{
		rel: cortexpack.File, max: cortexPackMaxBytes, create: !existed, perm: cortexPackFilePerm,
		update: func(op *cortexWriteOp) ([]byte, error) {
			if op.existed != existed || !bytes.Equal(op.before, change.Before) {
				return nil, errors.New("file_changed")
			}
			return change.After, nil
		},
	}})
}

func cortexPackChoose(ctx context.Context, w io.Writer, answers *bufio.Reader, entries []cortexPackEntryView) ([]string, error) {
	var ids []string
	for _, entry := range entries {
		if entry.Taken {
			continue
		}
		yes, err := cortexPackAsk(ctx, w, answers, "Take "+entry.ID+"?", entry.Suggested)
		if err != nil {
			return nil, err
		}
		if yes {
			ids = append(ids, entry.ID)
		}
	}
	return ids, nil
}

func cortexPackAsk(ctx context.Context, w io.Writer, answers *bufio.Reader, question string, suggested bool) (bool, error) {
	choices := "[y/N]"
	if suggested {
		choices = "[Y/n]"
	}
	fmt.Fprintf(w, "%s %s: ", question, choices)
	line, err := readInitLine(ctx, answers)
	if err != nil {
		fmt.Fprintln(w)
		return false, errCortexPackStopped
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "":
		return suggested, nil
	case "y", "yes":
		return true, nil
	case "n", "no":
		return false, nil
	}
	return false, errors.New("answer_unclear")
}

func cortexPackPrintEntries(w io.Writer, v cortexPackView) {
	fmt.Fprintf(w, "Pack: %s, version %d (%s)\nDigest: %s\nProject: %s\n\n", v.Pack, v.Version, v.Source, v.Digest, v.Project)
	for _, entry := range v.Entries {
		state := ""
		if entry.Taken {
			state = " (already in " + v.File + ")"
		} else if entry.Suggested {
			state = " (suggested)"
		}
		fmt.Fprintf(w, "%s%s\n  %s\n", entry.ID, state, entry.Rule)
	}
	fmt.Fprintln(w)
}

func cortexPackPrintDiff(w io.Writer, v cortexPackView) {
	where := "the pack's section changes; the rest of the file stays as it is"
	if v.NewFile {
		where = "new file"
	} else if !slices.ContainsFunc(v.Entries, func(entry cortexPackEntryView) bool { return entry.Taken }) {
		where = "added at the end; the existing text stays as it is"
	}
	fmt.Fprintf(w, "%s (%s):\n%s\n\n", v.File, where, strings.Join(v.Diff, "\n"))
}

func cortexPackFinish(e env, v cortexPackView, asJSON bool, text string) int {
	if asJSON {
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			e.errf("%s: the result could not be printed", v.Operation)
			return exitFailed
		}
		text = string(b)
	}
	fmt.Fprintln(e.stdout, text)
	return exitOK
}

func cortexPackFail(e env, name string, asJSON bool, err error) int {
	if errors.Is(err, errCortexPackStopped) {
		fmt.Fprintln(e.stdout, "Nothing was added; "+cortexpack.File+" is unchanged.")
		return exitOK
	}
	code := err.Error()
	var safe cortexSafeError
	switch {
	case errors.As(err, &safe):
		code = "project_unavailable"
	case errors.Is(err, cortexpack.ErrUnknownEntry):
		code = cortexpack.ErrUnknownEntry.Error()
	}
	msg := cortexPackMessage(code, err)
	if asJSON {
		b, _ := json.Marshal(map[string]string{"operation": name, "error": code, "message": msg})
		fmt.Fprintln(e.stdout, string(b))
	}
	e.errf("%s: %s: %s", name, code, msg)
	switch code {
	case "invalid_arguments", "choice_required", "unknown_entry", "answer_unclear":
		return exitUsage
	}
	return exitFailed
}

func cortexPackMessage(code string, err error) string {
	switch code {
	case "invalid_arguments":
		return "see looptender cortex pack --help"
	case "choice_required":
		return "nothing was written; without a terminal to ask in, or with --json, name the entries with --take ID,ID"
	case "unknown_entry":
		return "nothing was written; run looptender cortex pack preview for the entry IDs"
	case "answer_unclear":
		return "nothing was written; answer y or n"
	case "project_unavailable":
		return err.Error()
	case "not_a_working_tree":
		return "the project directory is not in a Git working tree"
	case "section_edited":
		return "conflict: the pack's section in AGENTS.md is not as the pack wrote it, so nothing was changed; edit it by hand, or delete the whole section and apply again"
	case "section_other_version":
		return "conflict: the pack's section in AGENTS.md was written by another pack version, and this version cannot update it; nothing was changed"
	case "not_a_regular_file":
		return "AGENTS.md is a symbolic link or not a regular file; nothing was written"
	case "file_not_text":
		return "AGENTS.md is not UTF-8 text; nothing was written"
	case "file_name_case":
		return "a file with the same name in different letter case is there; rename it to AGENTS.md first"
	case "file_too_large":
		return "AGENTS.md is larger than 1 MiB; nothing was written"
	case "file_locked":
		return "another writer holds this file; try again"
	case "file_changed", "file_missing":
		return "AGENTS.md changed after the preview; nothing was written, so preview it again"
	case "file_sync_unconfirmed":
		return "AGENTS.md was written, but saving it to disk could not be confirmed; check the file"
	case "safe_write_unsupported":
		return "writing is supported on macOS and Linux only; use the preview and add the section by hand"
	}
	return "the file could not be read or written safely; nothing was written"
}
