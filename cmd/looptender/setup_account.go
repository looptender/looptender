package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
)

var setupAccountsDir = ""

func setupCatalog() *accounts.File {
	return routeAccountCatalog(setupAccountsDir)
}

func setupProviderOf(kind, bbProvider string) string {
	switch kind {
	case "claude":
		return "claude-code"
	case "codex":
		return "codex"
	case "bb":
		return bbProvider
	}
	return kind
}

func setupAccountChoices(f *accounts.File, kind, bbProvider string) []accounts.Entry {
	if f == nil {
		return nil
	}
	var out []accounts.Entry
	for _, e := range f.Entries {
		switch kind {
		case "claude", "codex":
			if e.Provider == setupProviderOf(kind, "") && (e.Mode == "explicit_directory" || e.Mode == "inherited") {
				out = append(out, e)
			}
		case "bb":
			if e.Provider == "bb" || (bbProvider != "" && e.Provider == bbProvider) {
				out = append(out, e)
			}
		case "cursor":
			if e.Provider == "cursor" {
				out = append(out, e)
			}
		}
	}
	return out
}

func setupSelectionText(e accounts.Entry) string {
	switch e.Mode {
	case "explicit_directory":
		return "its own signed-in directory"
	case "inherited":
		return "your normal login"
	}
	return "managed by the provider"
}

const setupLabelWidth = 40

func setupLabel(e accounts.Entry) string { return bbLabel(e.Label, setupLabelWidth) }

func printSetupAccountChoices(w io.Writer, choices []accounts.Entry) {
	fmt.Fprintln(w, "  Your named accounts (looptender accounts list):")
	width := 0
	for _, e := range choices {
		width = max(width, utf8.RuneCountInString(setupLabel(e)))
	}
	for i, e := range choices {
		label := setupLabel(e)
		fmt.Fprintf(w, "    %d) %s%s  %s\n", i+1, label, strings.Repeat(" ", width-utf8.RuneCountInString(label)), setupSelectionText(e))
	}
}

func setupPickNumber(answer string, choices []accounts.Entry) (*accounts.Entry, bool, error) {
	n, err := strconv.Atoi(strings.TrimSpace(answer))
	if err != nil {
		return nil, false, nil
	}
	if n < 1 || n > len(choices) {
		return nil, true, fmt.Errorf("Choose a number from 1 to %d, a directory, or leave it blank.", len(choices))
	}
	e := choices[n-1]
	return &e, true, nil
}

func setupAccountEntry(id string) (*accounts.Entry, error) {
	id = strings.TrimSpace(id)
	f := setupCatalog()
	if f == nil {
		return nil, errors.New("--account: the accounts catalog could not be read, so the account cannot be named; leave --account out or check looptender accounts list")
	}
	e := accounts.Find(f, id)
	if e == nil {
		return nil, fmt.Errorf("--account: the accounts catalog has no entry with ID %q (looptender accounts list)", bbLabel(id, 40))
	}
	out := *e
	return &out, nil
}

func setupAccountDir(e *accounts.Entry, given string) string {
	if strings.TrimSpace(given) == "" && e != nil && e.Mode == "explicit_directory" {
		return e.Directory
	}
	return given
}

func setupCheckAccount(a *config.Agent, e *accounts.Entry) error {
	if e == nil {
		return nil
	}
	kind := a.Adapter
	_, dir := accounts.RouteSelection(*a)
	var why string
	switch {
	case kind == "bb":
		if e.Provider != "bb" && e.Provider != a.Provider {
			why = "the entry is for " + e.Provider + ", not for BB or this thread's provider (" + a.Provider + ")"
		}
	case dir != "" && e.Mode != "explicit_directory":
		why = "the entry uses " + setupSelectionText(*e) + ", but this route names its own account directory"
	}
	a.Account = e.ID
	if why == "" {
		if r := accounts.CheckRoute(&accounts.File{Entries: []accounts.Entry{*e}}, *a); r.Refused {
			why = accounts.RouteCheckText(r.Check)
		}
	}
	if why == "" {
		return nil
	}
	a.Account = ""
	return fmt.Errorf("account %q does not fit this route: %s. %s", setupLabel(*e), why, setupFitting(kind, a.Provider, dir))
}

func setupFitting(kind, provider, dir string) string {
	var names []string
	for _, c := range setupAccountChoices(setupCatalog(), kind, provider) {
		if dir != "" && (c.Mode != "explicit_directory" || filepath.Clean(c.Directory) != dir) {
			continue
		}
		names = append(names, fmt.Sprintf("%q", setupLabel(c)))
	}
	if len(names) == 0 {
		return "No named account fits it; name one with looptender accounts add."
	}
	return "Named accounts that fit it: " + strings.Join(names, ", ") + "."
}

func setupGroupFromLabel(label string) string {
	return fallbackAddSlug(label)
}
