package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/coordname"
	"github.com/looptender/looptender/internal/displayname"
	"github.com/looptender/looptender/internal/pinneddir"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

type nameTidyRow struct {
	Key      string     `json:"key"`
	Loop     string     `json:"loop"`
	Current  string     `json:"current"`
	Proposed string     `json:"proposed,omitempty"`
	Blocked  string     `json:"blocked,omitempty"`
	Origin   string     `json:"origin"`
	Chosen   bool       `json:"chosen,omitempty"`
	Archived bool       `json:"archived,omitempty"`
	Undo     string     `json:"undo,omitempty"`
	RenameID string     `json:"renameId,omitempty"`
	Renamed  *time.Time `json:"renamed,omitempty"`

	cfg      *config.Config
	stateDir string
	stored   *state.DisplayName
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
}

const (
	nameTidyBlockedSystem   = "Renaming a coordinator from this list is not supported on Windows. Set its name with looptender display-name."
	nameTidyBlockedFolder   = "Its state folder is inside a Git checkout or cannot be opened without following a link, so it is not renamed here."
	nameTidyBlockedFacts    = "Its coordinator role was recorded without a project and number, and its name does not say them, so no name can be proposed. Set one with looptender display-name."
	nameTidyBlockedProject  = "No project name has been confirmed for it, and its name does not give one, so no name can be proposed. Set one with looptender display-name."
	nameTidyBlockedProvider = "Its current route's provider is not known, so no name can be proposed."
	nameTidyBlockedRecord   = "Its name record cannot be read, so it is not renamed here."
)

var nameTidySupported = pinneddir.ChecksCheckouts

var (
	errNameTidySystem    = errors.New("renaming a coordinator from the list is not supported on Windows; nothing changed. Set its name with looptender display-name")
	errNameTidyGone      = errors.New("that loop is no longer in the list; nothing changed")
	errNameTidyChanged   = errors.New("the loop's name changed since the list was shown; nothing changed. Show the list again")
	errNameTidyNoUndo    = errors.New("that rename is not the loop's latest, or the name changed since it; nothing changed. Show the list again")
	errNameTidyBlocked   = errors.New("no rename is offered for that loop; nothing changed")
	errNameTidyAmbiguous = errors.New("more than one listed loop has that name; use the key from names --json; nothing changed")
	errNameTidyFolder    = errors.New("the loop's state folder is inside a Git checkout or cannot be opened without following a link; nothing changed")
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

type nameTidyShown struct {
	key, loop, name string
	live            bool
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
	var shown []nameTidyShown
	var cands []nameTidyCandidate
	for _, e := range f.Entries {
		cfg, ok := clientConfig(e)
		if !ok {
			out.UnreadableLoops++
			continue
		}
		naming := namingForConfig(cfg)
		ctrl, cerr := control.Load(e.StateDir)
		arch, aerr := control.LoadArchive(e.StateDir)
		live := cerr == nil && aerr == nil && !control.Archived(arch, ctrl)
		shown = append(shown, nameTidyShown{key: dockKey(e.ID), loop: e.Loop, name: naming.DisplayName, live: live})
		if c, ok := nameTidyCandidateOf(e, cfg, naming); ok {
			cands = append(cands, c)
		}
	}
	nameTidyPropose(cands, shown)
	for _, c := range cands {
		row := c.row
		if row.Proposed == "" && row.Blocked == "" && row.Undo == "" {
			continue
		}
		if row.Archived && !includeArchived {
			out.ArchivedLeftOut++
			continue
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}

func nameTidyCandidateOf(e registry.Entry, cfg *config.Config, naming loopNaming) (nameTidyCandidate, bool) {
	c := nameTidyCandidate{}
	c.row = nameTidyRow{Key: dockKey(e.ID), Loop: e.Loop, Current: naming.DisplayName, cfg: cfg, stateDir: e.StateDir}
	c.row.Origin, c.row.Chosen = nameTidyOrigin(naming.NameSource)
	ctrl, cerr := control.Load(e.StateDir)
	arch, aerr := control.LoadArchive(e.StateDir)
	c.row.Archived = cerr != nil || aerr != nil || control.Archived(arch, ctrl)
	roleCoordinator, roleProject, roleNumber := recordedCoordinatorRole(e.StateDir)
	var stored string
	var dn *state.DisplayName
	var prev *state.DisplayNamePrevious
	folderOK, recordOK := false, false
	if recs, err := state.ReadNameRecords(e.StateDir); err == nil {
		folderOK = recs.OutsideCheckout()
		var derr, perr error
		dn, derr = recs.DisplayName()
		prev, perr = recs.Previous()
		recs.Close()
		recordOK = derr == nil && perr == nil
	}
	if dn != nil {
		stored = dn.Name
	}
	c.row.stored = dn
	storedParse, storedOK := coordname.Parse(stored)
	shownParse, shownOK := coordname.Parse(naming.DisplayName)
	mentions := strings.Contains(strings.ToLower(naming.DisplayName+"\x00"+stored+"\x00"+e.Loop), "coordinator")
	if !roleCoordinator && !storedOK && !shownOK && !mentions {
		return c, false
	}
	if dn != nil && state.AutoDisplayNameSource(dn.Source) {
		storedOK = false
	}
	switch {
	case !nameTidySupported:
		c.row.Blocked = nameTidyBlockedSystem
		return c, true
	case !folderOK:
		c.row.Blocked = nameTidyBlockedFolder
		return c, true
	case !recordOK:
		c.row.Blocked = nameTidyBlockedRecord
		return c, true
	}
	if prev != nil && prev.Current(dn) {
		c.row.Undo = shownNameWith(cfg, prev.Record())
		c.row.RenameID = prev.ID
		at := prev.Renamed
		c.row.Renamed = &at
	}
	_, provider := currentThreadAndProvider(cfg)
	c.provider = coordname.ProviderName(provider, "")
	switch {
	case roleCoordinator && roleProject != "" && roleNumber > 0:
		c.project, c.number = roleProject, roleNumber
	case storedOK:
		c.project, c.number = storedParse.Project, storedParse.Number
	case shownOK:
		c.project, c.number = shownParse.Project, shownParse.Number
	case roleCoordinator:
		c.row.Blocked = nameTidyBlockedFacts
		return c, true
	default:
		c.row.Blocked = nameTidyBlockedProject
		return c, true
	}
	if c.provider == "" {
		c.row.Blocked = nameTidyBlockedProvider
	}
	return c, true
}

func nameTidyName(project, provider string, number int) string {
	name := state.CleanDisplayName(coordname.Name(project, provider, number))
	if masked, _ := displayname.MaskIdentifiers(name); masked != name {
		return ""
	}
	return name
}

func nameTidySameProject(a, b string) bool {
	if coordname.LooseKey(a) == coordname.LooseKey(b) {
		return true
	}
	ka, aClipped := strings.CutSuffix(strings.TrimSpace(a), "…")
	kb, bClipped := strings.CutSuffix(strings.TrimSpace(b), "…")
	ka, kb = coordname.LooseKey(ka), coordname.LooseKey(kb)
	if ka == "" || kb == "" {
		return false
	}
	return (aClipped && strings.HasPrefix(kb, ka)) || (bClipped && strings.HasPrefix(ka, kb))
}

func nameTidyNumberHolder(shown []nameTidyShown, project string, number int, self string) (nameTidyShown, bool) {
	for _, h := range shown {
		if h.key == self || !h.live {
			continue
		}
		if p, ok := coordname.Parse(h.name); ok && p.Number == number && nameTidySameProject(p.Project, project) {
			return h, true
		}
	}
	return nameTidyShown{}, false
}

func nameTidyPropose(cands []nameTidyCandidate, shown []nameTidyShown) {
	usedBy := func(name, self string) string {
		k := coordname.LooseKey(name)
		for _, h := range shown {
			if h.key != self && coordname.LooseKey(h.name) == k {
				return h.loop
			}
		}
		return ""
	}
	order := make([]int, 0, len(cands))
	for _, archived := range []bool{false, true} {
		for i := range cands {
			if cands[i].row.Archived == archived {
				order = append(order, i)
			}
		}
	}
	var proposed []nameTidyShown
	owner := map[string]int{}
	clash := map[int]bool{}
	for _, i := range order {
		c := &cands[i]
		if c.row.Blocked != "" || c.project == "" || c.provider == "" || c.number < 1 {
			continue
		}
		name := nameTidyName(c.project, c.provider, c.number)
		if name == "" {
			continue
		}
		if name == c.row.Current {
			continue
		}
		if holder, ok := nameTidyNumberHolder(shown, c.project, c.number, c.row.Key); ok {
			c.row.Blocked = fmt.Sprintf("Coordinator number %d of %s is already shown for loop %s, whatever its provider, so no rename is offered.", c.number, c.project, holder.loop)
			continue
		}
		if other := usedBy(name, c.row.Key); other != "" {
			c.row.Blocked = fmt.Sprintf("The proposed name %s is already shown for loop %s, so no rename is offered.", name, other)
			continue
		}
		if holder, ok := nameTidyNumberHolder(proposed, c.project, c.number, c.row.Key); ok {
			clash[i], clash[owner[holder.key]] = true, true
			c.row.Proposed = name
			continue
		}
		proposed = append(proposed, nameTidyShown{key: c.row.Key, loop: c.row.Loop, name: name, live: true})
		owner[c.row.Key] = i
		c.row.Proposed = name
	}
	for i := range clash {
		cands[i].row.Blocked = fmt.Sprintf("Another listed loop would get coordinator number %d of %s, so no rename is offered.", cands[i].number, cands[i].project)
		cands[i].row.Proposed = ""
	}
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

func sameDisplayName(a, b *state.DisplayName) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Name == b.Name && a.Source == b.Source && a.At.Equal(b.At)
}

var nameTidyBeforeOpen = func(string) {}

func nameTidyOpen(row nameTidyRow) (*state.NameRecords, error) {
	nameTidyBeforeOpen(row.stateDir)
	recs, err := state.OpenNameRecords(row.stateDir)
	if err != nil {
		return nil, errNameTidyFolder
	}
	return recs, nil
}

func nameTidyRename(regDir, key, from, to string, now time.Time) (nameTidyRow, string, error) {
	row, err := nameTidyFind(regDir, key)
	if err != nil {
		return row, "", err
	}
	if row.Blocked == nameTidyBlockedSystem {
		return row, "", errNameTidySystem
	}
	if row.Blocked != "" {
		return row, "", errNameTidyBlocked
	}
	if row.Current != from || row.Proposed == "" || row.Proposed != to {
		return row, "", errNameTidyChanged
	}
	recs, err := nameTidyOpen(row)
	if err != nil {
		return row, "", err
	}
	defer recs.Close()
	dn, err := recs.DisplayName()
	if err != nil || !sameDisplayName(dn, row.stored) || shownNameWith(row.cfg, dn) != from {
		return row, "", errNameTidyChanged
	}
	p, err := recs.Rename(dn, to, now)
	if err != nil {
		return row, "", err
	}
	row.RenameID = p.ID
	return row, shownNameWith(row.cfg, &state.DisplayName{Version: 1, Name: p.Replaced, Source: state.DisplayNameSet, At: p.Renamed}), nil
}

func nameTidyUndo(regDir, key, renameID string) (nameTidyRow, string, error) {
	if !state.ValidRenameID(renameID) {
		return nameTidyRow{}, "", errNameTidyNoUndo
	}
	if !nameTidySupported {
		return nameTidyRow{}, "", errNameTidySystem
	}
	row, err := nameTidyFind(regDir, key)
	if err != nil {
		return row, "", err
	}
	if row.RenameID != renameID {
		return row, "", errNameTidyNoUndo
	}
	recs, err := nameTidyOpen(row)
	if err != nil {
		return row, "", err
	}
	defer recs.Close()
	prev, perr := recs.Previous()
	dn, derr := recs.DisplayName()
	if perr != nil || derr != nil || prev == nil || prev.ID != renameID || !prev.Current(dn) {
		return row, "", errNameTidyNoUndo
	}
	if err := recs.Undo(*prev); err != nil {
		return row, "", err
	}
	return row, shownNameWith(row.cfg, prev.Record()), nil
}

func namesPersonCheckFor(goos string) bool {
	switch goos {
	case "darwin", "linux":
		return enrollByPerson() && !peerChainAgent(messagesChain, os.Getpid(), os.Getuid())
	}
	return false
}

var namesByPerson = func() bool { return namesPersonCheckFor(runtime.GOOS) }
