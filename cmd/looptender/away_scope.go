package main

import (
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

const (
	awayScopeAll   = "all"
	awayScopePhone = "phone"
)

const awayPhoneScopeUsage = "usage: looptender away phone-scope [--scope project:NAME | --scope loop:NAME ... | --scope all | --clear] [--directory DIR] [--json]"

type awayAllLoop struct {
	Project string `json:"project,omitempty"`
	Loop    string `json:"loop"`
	State   string `json:"state"`
}

type awayAllSelection struct {
	In  []awayAllLoop
	Out []awayAllLoop
}

func awayAllLoops(directory string) (awayAllSelection, error) {
	dir, err := registryDirectory(directory)
	if err != nil {
		return awayAllSelection{}, err
	}
	f, err := registry.Load(dir)
	if err != nil {
		return awayAllSelection{}, err
	}
	var sel awayAllSelection
	for _, entry := range f.Entries {
		one := awayAllLoop{Loop: entry.Loop}
		ctl, ctlErr := control.Load(entry.StateDir)
		if a, err := control.LoadArchive(entry.StateDir); err == nil && a != nil && ctlErr == nil && control.Archived(a, ctl) {
			one.State = "archived"
			sel.Out = append(sel.Out, one)
			continue
		}
		cfg, err := config.Load(entry.ConfigPath)
		if err == nil {
			one.Project, _, _ = awayProjectOf(cfg.Loop)
		}
		_, _, scopeErr := away.ParseScope(away.ScopeLoop + ":" + entry.Loop)
		switch {
		case err != nil:
			one.State = "its configuration could not be read"
		case ctlErr != nil:
			one.State = "its control record could not be read"
		case ctl.SupersededBy != "":
			one.State = "superseded"
		case ctl.Completed:
			one.State = "completed"
		case ctl.Stop:
			one.State = "stopped"
		case !ctl.Enabled:
			one.State = "disabled"
		case scopeErr != nil:
			one.State = "its name cannot be named in a scope"
		}
		if one.State != "" {
			sel.Out = append(sel.Out, one)
			continue
		}
		one.State = "running"
		if hold, _ := away.HoldOf(ctl); hold != "" {
			one.State = "in scope, held: " + awayHoldText(hold)
		}
		sel.In = append(sel.In, one)
	}
	order := func(a, b awayAllLoop) int {
		if c := strings.Compare(a.Project, b.Project); c != 0 {
			return c
		}
		return strings.Compare(a.Loop, b.Loop)
	}
	slices.SortFunc(sel.In, order)
	slices.SortFunc(sel.Out, order)
	return sel, nil
}

func (s awayAllSelection) text() string {
	var b strings.Builder
	projects := map[string]bool{}
	for _, l := range s.In {
		projects[l.Project] = true
	}
	fmt.Fprintf(&b, "all: %s in %s on this device, named and fixed now (a loop started later is covered only if it keeps one of these names, as a handoff successor that keeps its name does; away mode clears no hold or pause):", awayLoopCount(len(s.In)), awayCount(len(projects), "project", "projects"))
	last := "\x00"
	for _, l := range s.In {
		if l.Project != last {
			name := l.Project
			if name == "" {
				name = "(no repository)"
			}
			fmt.Fprintf(&b, "\n  %s:", name)
			last = l.Project
		}
		fmt.Fprintf(&b, "\n    %s (%s)", l.Loop, l.State)
	}
	if len(s.Out) > 0 {
		fmt.Fprintf(&b, "\nleft out: %d", len(s.Out))
		for _, l := range s.Out {
			fmt.Fprintf(&b, "\n    %s (%s)", l.Loop, l.State)
		}
	}
	return b.String()
}

func awayResolveScopes(dir, directory string, scopes []string, allowPhone bool) ([]string, []away.Project, string, error) {
	special := slices.Contains(scopes, awayScopeAll) || slices.Contains(scopes, awayScopePhone)
	if !special {
		return scopes, nil, "", nil
	}
	if len(scopes) != 1 {
		return nil, nil, "", errors.New("--scope all and --scope phone stand alone; name other projects or loops without them")
	}
	if scopes[0] == awayScopePhone {
		if !allowPhone {
			return nil, nil, "", errors.New("the phone scope cannot be made from itself; name projects and loops, or use --scope all")
		}
		p, err := away.LoadPhoneScope(dir)
		if err != nil {
			return nil, nil, "", err
		}
		if p == nil {
			return nil, nil, "", errors.New("no phone scope is saved; save one at the device with `looptender away phone-scope --scope project:NAME`")
		}
		return slices.Clone(p.Scope), slices.Clone(p.Projects), fmt.Sprintf("the phone scope saved %s: %s", p.ChangedAt.Local().Format("2006-01-02 15:04"), strings.Join(p.Scope, ", ")), nil
	}
	sel, err := awayAllLoops(directory)
	if err != nil {
		return nil, nil, "", err
	}
	switch {
	case len(sel.In) == 0:
		return nil, nil, "", errors.New("no loop on this device is current: " + sel.text())
	case len(sel.In) > away.MaxScopes:
		return nil, nil, "", fmt.Errorf("%d loops are current, more than the %d one absence may name; name projects with --scope project:NAME", len(sel.In), away.MaxScopes)
	}
	out := make([]string, 0, len(sel.In))
	for _, l := range sel.In {
		out = append(out, away.ScopeLoop+":"+l.Loop)
	}
	return out, nil, sel.text(), nil
}

func awayPhoneScopeCommand(e env, args []string) int {
	fs := flag.NewFlagSet("away phone-scope", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	var scopes awayScopeFlag
	fs.Var(&scopes, "scope", "project:NAME or loop:NAME (repeatable), or all: every current loop on this device, saved as names")
	clear := fs.Bool("clear", false, "remove the saved phone scope, so Telegram cannot start away mode")
	directory := fs.String("directory", "", "private registry directory (default: the registry in the user configuration directory)")
	asJSON := fs.Bool("json", false, "print the phone scope as JSON")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		e.errf("%s", awayPhoneScopeUsage)
		return exitUsage
	}
	if fs.NArg() != 0 || (*clear && len(scopes) > 0) {
		e.errf("%s", awayPhoneScopeUsage)
		return exitUsage
	}
	dir, err := awayDir()
	if err != nil {
		e.errf("away phone-scope: %v", err)
		return exitFailed
	}
	if *clear || len(scopes) > 0 {
		if !awayByPerson() {
			e.errf("away phone-scope refused: the phone scope is set only at the device, by a person: %s", awayNotPerson)
			return exitFailed
		}
	}
	switch {
	case *clear:
		if err := away.ClearPhoneScope(dir); err != nil {
			e.errf("away phone-scope: %v", err)
			return exitFailed
		}
		fmt.Fprintln(e.stdout, "phone scope cleared: /afk from Telegram is refused until one is saved")
		return exitOK
	case len(scopes) > 0:
		loops, err := awayLoops(*directory)
		if err != nil {
			e.errf("away phone-scope refused: the loop registry could not be read (%v); nothing changed", err)
			return exitFailed
		}
		resolved, known, note, err := awayResolveScopes(dir, *directory, scopes, false)
		if err != nil {
			e.errf("away phone-scope refused: %v; nothing changed", err)
			return exitUsage
		}
		if len(resolved) > away.MaxScopes {
			e.errf("away phone-scope refused: at most %d projects and loops; nothing changed", away.MaxScopes)
			return exitUsage
		}
		projects, err := awayCheckScopes(resolved, loops, known)
		if err != nil {
			e.errf("away phone-scope refused: %v; nothing changed", err)
			return exitUsage
		}
		p := away.PhoneScope{Scope: slices.Compact(slices.Sorted(slices.Values(resolved))), Projects: projects, ChangedAt: awayNow().UTC(), By: away.By{Kind: away.ByPerson, Device: awayDevice(), Check: away.CheckSession}}
		if err := away.SavePhoneScope(dir, p); err != nil {
			e.errf("away phone-scope refused: %v; nothing changed", err)
			return exitFailed
		}
		if note != "" {
			fmt.Fprintln(e.stdout, note)
		}
		fmt.Fprintf(e.stdout, "phone scope saved: %s. /afk from Telegram covers exactly these, and never more\n", strings.Join(p.Scope, ", "))
		return exitOK
	}
	p, err := away.LoadPhoneScope(dir)
	if err != nil {
		e.errf("away phone-scope: %v", err)
		return exitFailed
	}
	if *asJSON {
		return awayPrintJSON(e, struct {
			PhoneScope *away.PhoneScope `json:"phoneScope"`
		}{p})
	}
	fmt.Fprintln(e.stdout, awayPhoneScopeText(p))
	return exitOK
}

func awayPhoneScopeText(p *away.PhoneScope) string {
	if p == nil {
		return "phone scope: none saved, so /afk from Telegram is refused"
	}
	return fmt.Sprintf("phone scope: %s (saved %s)", strings.Join(p.Scope, ", "), p.ChangedAt.Local().Format("2006-01-02 15:04"))
}
