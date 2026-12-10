package main

import (
	"regexp"
	"strconv"
	"strings"
)

type dockBuild struct {
	Availability string `json:"availability"`
	Recorded     string `json:"recorded,omitempty"`
	Panel        string `json:"panel"`
	Order        string `json:"order,omitempty"`
	Text         string `json:"text"`
	Line         string `json:"line"`
}

const dockMaxBuild = 64

var dockRelease = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

func dockBuildKnown(label string) bool { return label != "" && label != "dev" }

func dockReleaseOrder(a, b string) (int, bool) {
	x, y := dockRelease.FindStringSubmatch(a), dockRelease.FindStringSubmatch(b)
	if x == nil || y == nil {
		return 0, false
	}
	for i := 1; i <= 3; i++ {
		p, err1 := strconv.Atoi(x[i])
		q, err2 := strconv.Atoi(y[i])
		if err1 != nil || err2 != nil {
			return 0, false
		}
		if p != q {
			if p < q {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

func dockBuildLabel(s string) string {
	s = strings.TrimSpace(s)
	if strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "unreadable"
	}
	return clip(s, dockMaxBuild)
}

func dockBuildOf(recorded, panel string) dockBuild {
	recorded, panel = dockBuildLabel(recorded), dockBuildLabel(panel)
	b := dockBuild{Recorded: recorded, Panel: panel}
	switch {
	case recorded == "":
		b.Availability, b.Text = "not_recorded", "Which looptender build ran its last check is not recorded."
	case !dockBuildKnown(recorded) && !dockBuildKnown(panel):
		b.Availability, b.Text = "unknown", "Its last check and this panel both ran a looptender build with no version recorded (dev), so whether they are the same build is unknown."
	case !dockBuildKnown(recorded):
		b.Availability, b.Text = "unknown", "Its last check ran a looptender build with no version recorded (dev); this panel is looptender "+panel+". Whether they are the same build is unknown."
	case !dockBuildKnown(panel):
		b.Availability, b.Text = "unknown", "Its last check ran looptender "+recorded+"; this panel is a build with no version recorded (dev). Whether they are the same build is unknown."
	case recorded == panel && strings.HasSuffix(panel, "-dirty"):
		b.Availability, b.Text = "unknown", "Its last check and this panel both ran looptender "+panel+", built with uncommitted changes, so whether they are the same build is unknown."
	case recorded == panel:
		b.Availability, b.Text = "same", "Its last check ran this panel's build, looptender "+panel+"."
	default:
		b.Availability = "different"
		if order, ok := dockReleaseOrder(recorded, panel); ok && order != 0 {
			b.Order = map[int]string{-1: "older", 1: "newer"}[order]
			b.Text = "Its last check ran looptender " + recorded + ", an " + b.Order + " release than this panel's " + panel + "."
			if b.Order == "newer" {
				b.Text = "Its last check ran looptender " + recorded + ", a newer release than this panel's " + panel + "."
			}
		} else {
			b.Text = "Its last check ran looptender " + recorded + "; this panel is looptender " + panel + ". They are different builds."
		}
	}
	b.Line = dockBuildLine(recorded, panel)
	return b
}

func dockBuildLine(recorded, panel string) string {
	r, p := shortBuildPair(recorded, panel)
	switch {
	case r == "":
		return "version unknown"
	case p == "" || (recorded == panel && !strings.HasSuffix(recorded, "-dirty")):
		return "last check ran " + r
	case recorded == panel:
		return "last check ran " + r + " (built with uncommitted changes)"
	}
	return "last check ran " + r + " · panel " + p
}

func dockLastBuild(st *statusOut, tl *timelineReport) string {
	if st != nil && st.State.LastCheck != nil && st.State.LastCheck.Version != "" {
		return st.State.LastCheck.Version
	}
	if tl != nil {
		for i := len(tl.Events) - 1; i >= 0; i-- {
			if r := tl.Events[i].Incident; r != nil && r.Kind == "tick" && r.Build != "" && r.Build != "unavailable" {
				return r.Build
			}
		}
	}
	return ""
}

func dockPanelVersionText(panel string) string {
	panel = dockBuildLabel(panel)
	if !dockBuildKnown(panel) {
		return "This page is served by a looptender build with no version recorded (dev)."
	}
	return "This page is served by looptender " + panel + "."
}

var (
	buildLabelShape = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]{0,63}$`)
	devBuildSuffix  = regexp.MustCompile(`^(.*-dev\.)([0-9a-f]{8,40})(-[A-Za-z0-9]+)?$`)
	bareSHA         = regexp.MustCompile(`^([0-9a-f]{8,40})(-dirty)?$`)
)

func shortBuildLabel(label string) string { return shortBuildLabelN(label, 7) }

func shortBuildLabelN(label string, n int) string {
	label = dockBuildLabel(label)
	if !dockBuildKnown(label) || label == "unreadable" || label == "unavailable" || !buildLabelShape.MatchString(label) {
		return ""
	}
	if m := devBuildSuffix.FindStringSubmatch(label); m != nil {
		return m[1] + m[2][:min(n, len(m[2]))] + m[3]
	}
	if m := bareSHA.FindStringSubmatch(label); m != nil {
		return m[1][:min(n, len(m[1]))] + m[2]
	}
	return label
}

func shortBuildPair(a, b string) (string, string) {
	sa, sb := shortBuildLabel(a), shortBuildLabel(b)
	if sa == "" || sb == "" || sa != sb || dockBuildLabel(a) == dockBuildLabel(b) {
		return sa, sb
	}
	for n := 8; n <= 40; n++ {
		if x, y := shortBuildLabelN(a, n), shortBuildLabelN(b, n); x != y {
			return x, y
		}
	}
	return dockBuildLabel(a), dockBuildLabel(b)
}
