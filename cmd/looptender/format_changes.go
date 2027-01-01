package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/state"
)

const (
	noticeAppFormat   = "app_format"
	formatChangesTold = 3
)

type appFormatStatus struct {
	State   string               `json:"state"`
	Changes []state.FormatChange `json:"changes,omitempty"`
}

func appFormatOf(stateDir string, now time.Time) *appFormatStatus {
	f, err := state.LoadFormatChanges(stateDir)
	if err != nil {
		return &appFormatStatus{State: "unreadable"}
	}
	recent := f.Recent(now)
	if len(recent) == 0 {
		return nil
	}
	return &appFormatStatus{State: "recorded", Changes: recent}
}

func formatAppName(app, version string) string {
	name := accountProviderLabel(app)
	switch app {
	case "bb":
		name = "BB"
	case "claude":
		name = "Claude Code"
	}
	return strings.TrimSpace(name + " " + version)
}

func formatChangeText(c state.FormatChange) string {
	if c.Kind == adapter.ShapeEventType {
		return "sends an event Looptender does not know (" + c.Key + ")"
	}
	field, kind, ok := adapter.FieldChange(c.Key)
	switch {
	case !ok:
		return "sends a field Looptender does not know"
	case kind == "":
		return "no longer sends " + field
	}
	return "sends " + field + " as " + kind
}

type appFormatGroup struct {
	app, version string
	since, last  time.Time
	changes      []state.FormatChange
}

func appFormatGroups(changes []state.FormatChange) []appFormatGroup {
	var out []appFormatGroup
	for _, c := range changes {
		i := slices.IndexFunc(out, func(g appFormatGroup) bool { return g.app == c.App && g.version == c.Version })
		if i < 0 {
			out = append(out, appFormatGroup{app: c.App, version: c.Version, since: c.FirstAt})
			i = len(out) - 1
		}
		g := &out[i]
		if c.LastAt.After(g.last) {
			g.last = c.LastAt
		}
		if c.FirstAt.Before(g.since) {
			g.since = c.FirstAt
		}
		if !slices.ContainsFunc(g.changes, func(o state.FormatChange) bool { return o.Kind == c.Kind && o.Key == c.Key }) {
			g.changes = append(g.changes, c)
		}
	}
	for _, g := range out {
		slices.SortFunc(g.changes, func(a, b state.FormatChange) int {
			return cmp.Or(cmp.Compare(b.Kind, a.Kind), cmp.Compare(a.Key, b.Key))
		})
	}
	return latestFormatGroups(out)
}

func latestFormatGroups(groups []appFormatGroup) []appFormatGroup {
	slices.SortStableFunc(groups, func(a, b appFormatGroup) int {
		return cmp.Or(cmp.Compare(a.app, b.app), b.last.Compare(a.last), b.since.Compare(a.since), cmp.Compare(len(b.changes), len(a.changes)), cmp.Compare(b.version, a.version))
	})
	var out []appFormatGroup
	for _, g := range groups {
		i := slices.IndexFunc(out, func(newer appFormatGroup) bool { return newer.app == g.app && newer.covers(g) })
		if i < 0 {
			out = append(out, g)
		} else if g.since.Before(out[i].since) {
			out[i].since = g.since
		}
	}
	return out
}

func (g appFormatGroup) covers(o appFormatGroup) bool {
	return !slices.ContainsFunc(o.changes, func(c state.FormatChange) bool {
		return !slices.ContainsFunc(g.changes, func(h state.FormatChange) bool { return h.Kind == c.Kind && h.Key == c.Key })
	})
}

func (g appFormatGroup) fieldsKey() string {
	var b strings.Builder
	for _, c := range g.changes {
		b.WriteString(c.Kind + "\x00" + c.Key + "\x00")
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:6])
}

func (g appFormatGroup) text() string {
	var said []string
	for i, c := range g.changes {
		if i == formatChangesTold {
			said = append(said, fmt.Sprintf("%d more", len(g.changes)-i))
			break
		}
		said = append(said, formatChangeText(c))
	}
	return formatAppName(g.app, g.version) + " changed what it sends: " + strings.Join(said, "; ") + "."
}

func printAppFormat(w io.Writer, s *appFormatStatus) {
	if s == nil {
		return
	}
	if s.State == "unreadable" {
		fmt.Fprintln(w, "app format: the record could not be read; "+state.FormatChangesName+" is left as it is and nothing is recorded")
		return
	}
	for _, g := range appFormatGroups(s.Changes) {
		fmt.Fprintf(w, "app format: %s First seen %s.\n", g.text(), when(g.since))
	}
}

func doctorAppFormat(r *doctorReport, stateDir string, now time.Time) {
	s := appFormatOf(stateDir, now)
	if s == nil {
		return
	}
	if s.State == "unreadable" {
		r.add("supervisor.app_format", "unavailable", "The record of changes in what an app sends could not be read.", "Move "+state.FormatChangesName+" out of the loop's state directory; the next change starts a new one.")
		return
	}
	for _, g := range appFormatGroups(s.Changes) {
		r.add("supervisor.app_format", "warning", g.text()+" Looptender may misread this app: a limit or an error can be shown as unknown.",
			"Check for a newer Looptender. If there is none, report the names above; they are field names and types, never values.")
	}
}

func appFormatNotices(loops []dockLoop) []panelNotice {
	var all []state.FormatChange
	for _, l := range loops {
		if !archivedLoop(l) {
			all = append(all, l.FormatChanges...)
		}
	}
	var out []panelNotice
	for _, g := range appFormatGroups(all) {
		out = append(out, panelNotice{ID: noticeID(noticeAppFormat, g.app, time.Time{}, g.fieldsKey()), Kind: noticeAppFormat, Severity: sevNormal, Since: g.since,
			Text: g.text() + " Looptender may misread it.", Group: noticeAppFormat, GroupText: "{n} apps changed what they send, and Looptender may misread them."})
	}
	return out
}
