package main

import (
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
)

const (
	dockMaxAccountUses   = 32
	dockMaxAccountRoutes = 8
	dockMaxAccountLoops  = 8
	dockMaxAccountDir    = 512
)

type dockAccountFacts struct {
	provider, selection, dir, group string
	bb                              bbThreadRef
}

func dockAccountFactsOf(a config.Agent) dockAccountFacts {
	selection, dir := accounts.RouteSelection(a)
	f := dockAccountFacts{provider: a.Provider, selection: selection, dir: dir, group: a.Group}
	if a.BB != nil {
		f.bb = bbRef(a.BB)
	}
	return f
}

type dockAccountUse struct {
	Card      string             `json:"card,omitempty"`
	Context   string             `json:"context,omitempty"`
	Provider  string             `json:"provider,omitempty"`
	Selection string             `json:"selection,omitempty"`
	Group     string             `json:"group,omitempty"`
	Directory string             `json:"directory,omitempty"`
	Add       string             `json:"add,omitempty"`
	Title     string             `json:"title,omitempty"`
	Routes    []dockAccountRoute `json:"routes"`
	Omitted   int                `json:"omitted,omitempty"`
	Reading   dockText           `json:"reading"`
	Out       bool               `json:"out,omitempty"`
}

type dockAccountRoute struct {
	Route     string   `json:"route"`
	Title     string   `json:"title"`
	BBThread  bool     `json:"bbThread,omitempty"`
	CheckText string   `json:"checkText,omitempty"`
	Loops     []string `json:"loops"`
	Omitted   int      `json:"omitted,omitempty"`
}

func dockAccountUses(r dockReport, v accounts.View, f *accounts.File, identifiers bool, now time.Time) ([]dockAccountUse, int) {
	type acc struct {
		use    dockAccountUse
		facts  dockAccountFacts
		routes map[string]int
	}
	byKey := map[string]*acc{}
	order := []string{}
	for _, c := range v.Cards {
		k := "card:" + c.ID
		byKey[k] = &acc{use: dockAccountUse{Card: c.ID, Routes: []dockAccountRoute{}}, routes: map[string]int{}}
		order = append(order, k)
	}
	usage := map[string]dockUsageTarget{}
	for _, x := range r.Routes {
		usage[x.Key] = x.Usage
	}
	var unnamed []string
	for _, l := range r.Loops {
		for _, e := range l.Chain.Entries {
			a := e.CatalogAccount
			if a == nil {
				continue
			}
			var k string
			switch {
			case a.Assigned == "by_you" && a.Account != "":
				k = "card:" + a.Account
			case a.Context != "":
				k = "context:" + a.Context
			default:
				continue
			}
			x := byKey[k]
			if x == nil {
				if a.Assigned == "by_you" {
					continue
				}
				x = &acc{use: dockAccountUse{Context: a.Context, Routes: []dockAccountRoute{}}, facts: e.acct, routes: map[string]int{}}
				byKey[k] = x
				unnamed = append(unnamed, k)
			}
			if _, ok := usage[e.Route]; !ok {
				usage[e.Route] = e.Usage
			}
			i, ok := x.routes[e.Route]
			if !ok {
				if len(x.use.Routes) >= dockMaxAccountRoutes {
					x.use.Omitted++
					x.routes[e.Route] = -1
					continue
				}
				title := e.Title
				if e.TitleAccount != "" {
					title += " on " + e.TitleAccount
				}
				rt := dockAccountRoute{Route: e.Route, Title: clip(title, 80), BBThread: e.acct.selection == "bb_thread", Loops: []string{}}
				if a.Check == accounts.RouteProviderMismatch || a.Check == accounts.RouteDirectoryMismatch {
					rt.CheckText = accounts.RouteCheckText(a.Check)
				}
				x.use.Routes = append(x.use.Routes, rt)
				i = len(x.use.Routes) - 1
				x.routes[e.Route] = i
			}
			if i < 0 {
				continue
			}
			rt := &x.use.Routes[i]
			if n := len(rt.Loops); n > 0 && rt.Loops[n-1] == l.Key {
				continue
			}
			if len(rt.Loops) >= dockMaxAccountLoops {
				rt.Omitted++
				continue
			}
			rt.Loops = append(rt.Loops, l.Key)
		}
	}
	order = append(order, unnamed...)
	omitted := 0
	if len(order) > dockMaxAccountUses {
		omitted, order = len(order)-dockMaxAccountUses, order[:dockMaxAccountUses]
	}
	out := make([]dockAccountUse, 0, len(order))
	for _, k := range order {
		x := byKey[k]
		u := x.use
		var readings []dockRouteReading
		for _, rt := range u.Routes {
			if t, ok := usage[rt.Route]; ok && rt.CheckText == "" {
				readings = append(readings, dockRouteReading{title: rt.Title, usage: t})
			}
		}
		u.Reading, u.Out = dockAccountReading(readings, len(u.Routes)+u.Omitted, now)
		if u.Context != "" {
			u.Provider, u.Selection, u.Group = clip(x.facts.provider, dockMaxText), x.facts.selection, clip(x.facts.group, dockMaxText)
			show := identifiers && len(x.facts.dir) <= dockMaxAccountDir
			if show {
				u.Directory = x.facts.dir
			}
			u.Title = dockAccountTitle(u.Provider)
			u.Add = dockAccountAddCommand(x.facts, show)
		}
		out = append(out, u)
	}
	return out, omitted
}

type dockRouteReading struct {
	title string
	usage dockUsageTarget
}

func dockAccountReading(rs []dockRouteReading, routes int, now time.Time) (dockText, bool) {
	if routes == 0 {
		return nil, false
	}
	var newest, out *dockRouteReading
	var outWin *dockUsageWindow
	for i := range rs {
		r := &rs[i]
		if r.usage.Availability == "unavailable" || r.usage.ObservedAt == nil {
			continue
		}
		if newest == nil || r.usage.ObservedAt.After(*newest.usage.ObservedAt) {
			newest = r
		}
		if w := dockUsedUpWindow(r.usage); (w != nil || len(r.usage.UsedUp) > 0) && (out == nil || r.usage.ObservedAt.After(*out.usage.ObservedAt)) {
			out, outWin = r, w
		}
	}
	switch {
	case out != nil:
		read := dockAgo(now, *out.usage.ObservedAt)
		var s dockText
		if routes > 1 {
			s = txt(out.title + ": ")
		}
		if outWin == nil {
			return txt(s, out.usage.UsedUp), true
		}
		s = txt(s, dockCapital(outWin.Name)+" allowance was out when read "+read)
		if outWin.ResetsAt != nil {
			return txt(s, " · resets ", dockUntil(now, *outWin.ResetsAt)), true
		}
		return txt(s, " · no reset time was reported"), true
	case newest == nil:
		if routes == 1 {
			return txt("No usage reading is recorded for its route."), false
		}
		return txt("No usage reading is recorded for its routes."), false
	case newest.usage.Availability == "stale":
		return txt("Not out when read " + dockAgo(now, *newest.usage.ObservedAt) + "; every window it describes has ended since"), false
	}
	return txt("Not out when read " + dockAgo(now, *newest.usage.ObservedAt)), false
}

func dockUsedUpWindow(u dockUsageTarget) *dockUsageWindow {
	for i, w := range u.Windows {
		if !w.Stale && w.UsedPercent >= 100 {
			return &u.Windows[i]
		}
	}
	return nil
}

func dockAccountAddCommand(f dockAccountFacts, identifiers bool) string {
	s := "looptender accounts add --label ACCOUNT_LABEL"
	switch {
	case f.selection == "bb_thread":
		return s + " --provider bb --selection externally_managed"
	case f.provider == "antigravity":
		return s + " --provider antigravity --selection inherited"
	case f.provider != "claude-code" && f.provider != "codex":
		p := f.provider
		if p != "cursor" {
			p = "other"
		}
		return s + " --provider " + p + " --selection externally_managed"
	}
	s += " --provider " + f.provider + " --selection " + f.selection
	if f.selection == "explicit_directory" {
		dir := "ACCOUNT_DIRECTORY"
		if identifiers {
			dir = shellQuote(f.dir)
		}
		s += " --account-dir " + dir
	}
	return s
}

func dockAccountTitle(provider string) string {
	return strings.TrimSpace(accountProviderLabel(provider) + " routes (account unknown)")
}
