package main

import (
	"slices"
	"time"
)

const studioMaxNotices = 64

type studioNotice struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Severity  string    `json:"severity"`
	Loop      string    `json:"loop,omitempty"`
	Name      string    `json:"name,omitempty"`
	Text      string    `json:"text"`
	Since     time.Time `json:"since"`
	Group     string    `json:"group"`
	GroupText string    `json:"groupText"`
	EndText   string    `json:"endText,omitempty"`
}

func studioNoticesOf(notices []panelNotice, identifiers bool) []studioNotice {
	sorted := slices.Clone(notices)
	sortNotices(sorted)
	out := []studioNotice{}
	for _, n := range sorted[:min(len(sorted), studioMaxNotices)] {
		row := studioNotice{ID: n.ID, Kind: n.Kind, Severity: n.Severity, Loop: n.Loop, Text: n.Text, Since: n.Since, Group: n.Group, GroupText: n.GroupText, EndText: n.EndText}
		switch {
		case n.Loop == "":
		case !identifiers:
			row.Text, row.EndText = n.unnamedText, n.unnamedEndText
		case n.Name != noticeUnnamed:
			row.Name = n.Name
		}
		out = append(out, row)
	}
	return out
}
