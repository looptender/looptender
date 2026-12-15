package main

import (
	"errors"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/coordname"
	"github.com/looptender/looptender/internal/displayname"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

type nameTidyRow struct {
	Key      string     `json:"key"`
	Loop     string     `json:"loop"`
	Current  string     `json:"current"`
	Proposed string     `json:"proposed,omitempty"`
	Origin   string     `json:"origin"`
	Chosen   bool       `json:"chosen,omitempty"`
	Archived bool       `json:"archived,omitempty"`
	Undo     string     `json:"undo,omitempty"`
	Renamed  *time.Time `json:"renamed,omitempty"`

	stateDir string
	stored   string
}

type nameTidyList struct {
	Rows             []nameTidyRow `json:"rows"`
	ArchivedLeftOut  int           `json:"archivedLeftOut,omitempty"`
	UnreadableLoops  int           `json:"unreadableLoops,omitempty"`
	IncludesArchived bool          `json:"includesArchived,omitempty"`
}

type nameTidyCandidate struct {
	row      nameTidyRow
	project  string
	number   int
	provider string
	keep     bool
}

var (
	errNameTidyGone      = errors.New("that loop is no longer in the list; nothing changed")
	errNameTidyChanged   = errors.New("the loop's name changed since the list was shown; nothing changed. Show the list again")
	errNameTidyNoUndo    = errors.New("there is no rename of that loop to undo; nothing changed")
	errNameTidyRecord    = errors.New("the loop's name record cannot be read; nothing changed")
	errNameTidyAmbiguous = errors.New("more than one listed loop has that name; use the key from names --json; nothing changed")
)

var (
	nameTidyNumber     = regexp.MustCompile(`(?i)coordinator[\s_-]*(\d{1,3})(?:\D|$)`)
	nameTidyIDSuffix   = regexp.MustCompile(`(?i)[-_]?coordinator(?:[-_]\d{1,3})?(?:-r\d+)?$`)
	nameTidyCoordinate = "coordinator"
)

func nameTidyOrigin(source string) (string, bool) {
	switch source {
	case state.DisplayNameSet:
		return "set at setup or by hand", true
	case state.DisplayNameInherited:
		return "carried over from the loop it continues", true
	case state.DisplayNameThreadTitle, state.DisplayNameTitleTrimmed, state.DisplayNameInheritedTitle:
		return "taken from the BB thread's title", false
	}
	return "the loop's ID", false
}

func nameTidyRows(regDir string, includeArchived bool) (nameTidyList, error) {
	out := nameTidyList{Rows: []nameTidyRow{}, IncludesArchived: includeArchived}
	dir, err := registryDirectory(regDir)
	if err != nil {
		return out, err
	}
	f, err := registry.Load(dir)
	if err != nil {
		return out, err
	}
	var live, archived []nameTidyCandidate
	for _, e := range f.Entries {
		c, ok, readable := nameTidyCandidateOf(e)
		if !readable {
			out.UnreadableLoops++
			continue
		}
		if !ok {
			continue
		}
		if c.row.Archived {
			archived = append(archived, c)
		} else {
			live = append(live, c)
		}
	}
	taken := map[string]map[int]bool{}
	live = nameTidyNumbers(live, taken)
	archived = nameTidyNumbers(archived, taken)
	for _, group := range [][]nameTidyCandidate{live, archived} {
		for _, c := range group {
			row := c.row
			proposed := ""
			if c.project != "" && c.provider != "" {
				proposed = state.CleanDisplayName(coordname.Name(c.project, c.provider, c.number))
			}
			if masked, _ := displayname.MaskIdentifiers(proposed); masked == proposed && proposed != "" && proposed != row.Current {
				row.Proposed = proposed
			}
			if row.Proposed == "" && row.Undo == "" {
				continue
			}
			if row.Archived && !includeArchived {
				out.ArchivedLeftOut++
				continue
			}
			out.Rows = append(out.Rows, row)
		}
	}
	return out, nil
}

func nameTidyNumbers(group []nameTidyCandidate, taken map[string]map[int]bool) []nameTidyCandidate {
	claim := func(project string, n int) bool {
		k := coordname.LooseKey(project)
		if taken[k] == nil {
			taken[k] = map[int]bool{}
		}
		if taken[k][n] {
			return false
		}
		taken[k][n] = true
		return true
	}
	for i := range group {
		if group[i].number > 0 && group[i].keep && !claim(group[i].project, group[i].number) {
			group[i].number = 0
		}
	}
	for i := range group {
		if group[i].number > 0 && !group[i].keep && !claim(group[i].project, group[i].number) {
			group[i].number = 0
		}
	}
	for i := range group {
		if group[i].number == 0 && group[i].project != "" {
			n := coordname.LowestFree(taken[coordname.LooseKey(group[i].project)])
			claim(group[i].project, n)
			group[i].number = n
		}
	}
	return group
}

func nameTidyCandidateOf(e registry.Entry) (nameTidyCandidate, bool, bool) {
	cfg, ok := nameTidyConfig(e)
	if !ok {
		return nameTidyCandidate{}, false, false
	}
	dn, err := state.LoadDisplayName(e.StateDir)
	if err != nil {
		return nameTidyCandidate{}, false, false
	}
	prev, perr := state.LoadDisplayNamePrevious(e.StateDir)
	if perr != nil {
		return nameTidyCandidate{}, false, false
	}
	naming := namingForConfig(cfg)
	_, provider := currentThreadAndProvider(cfg)
	c := nameTidyCandidate{provider: coordname.ProviderName(provider, "")}
	c.row = nameTidyRow{Key: dockKey(e.ID), Loop: e.Loop, Current: naming.DisplayName, stateDir: e.StateDir}
	source := naming.NameSource
	if dn != nil {
		c.row.stored = dn.Name
	}
	c.row.Origin, c.row.Chosen = nameTidyOrigin(source)
	ctrl, cerr := control.Load(e.StateDir)
	arch, aerr := control.LoadArchive(e.StateDir)
	c.row.Archived = cerr != nil || aerr != nil || control.Archived(arch, ctrl)
	if prev != nil && dn != nil && dn.Name == prev.Replaced {
		c.row.Undo = nameTidyUndoName(cfg, prev)
		at := prev.Renamed
		c.row.Renamed = &at
	}
	if c.provider == "" {
		return c, c.row.Undo != "", true
	}
	shown, shownOK := coordname.Parse(naming.DisplayName)
	stored, storedOK := coordname.Parse(c.row.stored)
	if project, number, ok := recordedCoordinatorRole(e.StateDir); ok {
		c.project, c.number, c.keep = project, number, true
		return c, true, true
	}
	switch {
	case storedOK:
		c.project, c.number, c.keep = stored.Project, stored.Number, true
		return c, true, true
	case shownOK:
		c.project, c.number, c.keep = shown.Project, shown.Number, true
		return c, true, true
	}
	if !strings.Contains(strings.ToLower(naming.DisplayName+"\x00"+c.row.stored+"\x00"+e.Loop), nameTidyCoordinate) {
		return c, false, true
	}
	c.project = nameTidyProject(cfg, e.Loop)
	for _, s := range []string{c.row.stored, naming.DisplayName, e.Loop} {
		if m := nameTidyNumber.FindStringSubmatch(s); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil && n >= 1 {
				c.number = n
				break
			}
		}
	}
	return c, true, true
}

func nameTidyConfig(e registry.Entry) (*config.Config, bool) {
	if cfg, ok := clientConfig(e); ok {
		return cfg, true
	}
	cfg, err := config.Load(e.ConfigPath)
	if err != nil || cfg.Loop.Name != e.Loop {
		return nil, false
	}
	a, aerr := filepath.EvalSymlinks(cfg.Loop.StateDir)
	b, berr := filepath.EvalSymlinks(e.StateDir)
	if aerr != nil || berr != nil || a != b {
		return nil, false
	}
	return cfg, true
}

func nameTidyProject(cfg *config.Config, loop string) string {
	if repos := cfg.Loop.Progress.Repositories; len(repos) > 0 {
		if p := coordname.ProjectFromName(coordname.FolderName(filepath.Clean(repos[0]))); p != "" {
			return p
		}
	}
	if p := coordname.ProjectFromName(nameTidyIDSuffix.ReplaceAllString(loop, "")); p != "" {
		return p
	}
	return "Project"
}

func nameTidyUndoName(cfg *config.Config, prev *state.DisplayNamePrevious) string {
	if prev.Absent {
		return cfg.Loop.Name
	}
	if masked, _ := displayname.MaskIdentifiers(prev.Name); masked != "" {
		return masked
	}
	return prev.Name
}

func nameTidyFind(regDir, key string) (nameTidyRow, error) {
	list, err := nameTidyRows(regDir, true)
	if err != nil {
		return nameTidyRow{}, err
	}
	var found []nameTidyRow
	for _, row := range list.Rows {
		if row.Key == key || row.Loop == key {
			found = append(found, row)
		}
	}
	switch len(found) {
	case 0:
		return nameTidyRow{}, errNameTidyGone
	case 1:
		return found[0], nil
	}
	return nameTidyRow{}, errNameTidyAmbiguous
}

func nameTidyRename(regDir, key, from, to string, now time.Time) (nameTidyRow, error) {
	row, err := nameTidyFind(regDir, key)
	if err != nil {
		return row, err
	}
	if row.Current != from || row.Proposed == "" || row.Proposed != to {
		return row, errNameTidyChanged
	}
	dn, err := state.LoadDisplayName(row.stateDir)
	if err != nil {
		return row, errNameTidyRecord
	}
	if (dn == nil && row.stored != "") || (dn != nil && dn.Name != row.stored) {
		return row, errNameTidyChanged
	}
	if err := state.SaveDisplayNamePrevious(row.stateDir, dn, to, now); err != nil {
		return row, err
	}
	if err := state.SaveDisplayName(row.stateDir, to, state.DisplayNameSet, now); err != nil {
		return row, err
	}
	return row, nil
}

func nameTidyUndo(regDir, key, from string) (nameTidyRow, error) {
	row, err := nameTidyFind(regDir, key)
	if err != nil {
		return row, err
	}
	if row.Undo == "" {
		return row, errNameTidyNoUndo
	}
	if row.Current != from {
		return row, errNameTidyChanged
	}
	prev, err := state.LoadDisplayNamePrevious(row.stateDir)
	if err != nil || prev == nil {
		return row, errNameTidyNoUndo
	}
	dn, err := state.LoadDisplayName(row.stateDir)
	if err != nil || dn == nil || dn.Name != prev.Replaced {
		return row, errNameTidyChanged
	}
	if err := state.RestoreDisplayName(row.stateDir, *prev); err != nil {
		return row, err
	}
	return row, nil
}
