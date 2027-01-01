package main

import (
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/router/route"
)

const (
	studioUseInUse = "in_use"
	studioUseNext  = "next"

	studioServingFresh = time.Hour
)

type studioProviderUse struct {
	Provider     string              `json:"provider"`
	ProviderName string              `json:"providerName"`
	InUse        []string            `json:"inUse"`
	InUseBasis   string              `json:"inUseBasis"`
	Router       string              `json:"servedByRouter,omitempty"`
	Next         string              `json:"next,omitempty"`
	NextState    string              `json:"nextState"`
	Switch       string              `json:"switch"`
	NextBasis    string              `json:"nextBasis,omitempty"`
	Skipped      []string            `json:"skipped,omitempty"`
	Unknown      []studioUnknownLoop `json:"unknown,omitempty"`
	NoLoops      bool                `json:"noLoops,omitempty"`
	Text         string              `json:"text"`
	routerLoop   bool
	routerAt     time.Time
	seen         map[string]time.Time
	now          time.Time
	passed       []string
	paused       []string
	held         []string
	refused      []string
	nearlyFull   bool
	unknownWhy   string
}

type studioRoom int

const (
	studioRoomUnknown studioRoom = iota
	studioRoomYes
	studioRoomAvoided
	studioRoomUsedUp
	studioRoomPaused
	studioRoomModel
)

func studioAccountRoom(a studioAccount, now time.Time) studioRoom {
	if a.State != "reported" || a.Stale || len(a.Windows) == 0 {
		return studioRoomUnknown
	}
	set := route.Defaults()
	var ws []route.Window
	for _, w := range a.Windows {
		if w.Ended {
			continue
		}
		if w.UsedPercent == nil {
			return studioRoomUnknown
		}
		if w.Kind == "other" {
			if *w.UsedPercent >= set.Soft {
				return studioRoomModel
			}
			continue
		}
		rw := route.Window{Name: w.Name, UsedPercent: *w.UsedPercent, At: now}
		if w.ResetsAt != nil {
			rw.ResetsAt = *w.ResetsAt
		}
		ws = append(ws, rw)
	}
	switch route.RoomOf(ws, set, "", now) {
	case route.RoomFull:
		return studioRoomUsedUp
	case route.RoomAvoided:
		return studioRoomAvoided
	}
	return studioRoomYes
}

var studioRouterRoom = map[string]studioRoom{
	"open":    studioRoomYes,
	"unread":  studioRoomYes,
	"avoided": studioRoomAvoided,
	"full":    studioRoomUsedUp,
	"paused":  studioRoomPaused,
}

func studioPlaceAccounts(out *studioAccounts, uses []accountuse.AccountUse, loops studioLoopsRead, switching *studioSwitching, now time.Time) {
	unknownBy := studioUnknownByProvider(loops.unknown)
	rowOf := map[string]int{}
	var providers []string
	byProvider := map[string][]int{}
	for i, a := range out.Items {
		rowOf[a.ID] = i
		if switching != nil && switching.router != nil {
			if at, ok := switching.router.restricted[a.ID]; ok {
				out.Items[i].RestrictedAt = &at
				out.Items[i].RestrictionUnsaved = switching.router.unsaved[a.ID]
			}
			if at, ok := switching.router.stateHeld[a.ID]; ok {
				out.Items[i].DefaultLoginHeldAt = &at
				out.Items[i].DefaultLoginUnsaved = !switching.router.stateSafe[a.ID]
			}
			out.Items[i].ReadingsDisagree = a.DefaultLogin && switching.router.disagrees[a.ID]
		}
		p := studioCanonicalProvider(a.Provider)
		if p == "" {
			continue
		}
		if _, ok := byProvider[p]; !ok {
			providers = append(providers, p)
		}
		byProvider[p] = append(byProvider[p], i)
	}
	for _, u := range uses {
		for _, e := range u.Entries {
			if i, ok := rowOf[u.Handle]; ok {
				rowOf[e.Handle] = i
			}
		}
	}
	inUse := map[string][]int{}
	fromLoops := map[string]bool{}
	loopRow := map[int]bool{}
	seenAt := map[int]time.Time{}
	routerRow := map[string]int{}
	for _, u := range uses {
		i, ok := rowOf[u.Handle]
		if !ok {
			continue
		}
		p := studioCanonicalProvider(out.Items[i].Provider)
		for _, l := range u.Loops {
			if l.Basis != accountuse.BasisStated && l.Basis != accountuse.BasisObserved {
				continue
			}
			if !studioContainsInt(inUse[p], i) {
				inUse[p] = append(inUse[p], i)
			}
			fromLoops[p] = true
			loopRow[i] = true
			if l.Basis == accountuse.BasisObserved && l.ObservedAt != nil {
				if at, ok := seenAt[i]; !ok || l.ObservedAt.Before(at) {
					seenAt[i] = *l.ObservedAt
				}
			}
		}
	}
	if switching != nil && switching.On && switching.serving != "" && !switching.servingAt.IsZero() && now.Sub(switching.servingAt) <= studioServingFresh {
		if i, ok := rowOf[switching.serving]; ok && studioCanonicalProvider(out.Items[i].Provider) == "claude-code" {
			routerRow["claude-code"] = i
			if !studioContainsInt(inUse["claude-code"], i) {
				inUse["claude-code"] = append(inUse["claude-code"], i)
			}
		}
	}
	basis := func(p string) string {
		_, router := routerRow[p]
		switch {
		case router && fromLoops[p]:
			return "loops_and_router"
		case router:
			return "router"
		case fromLoops[p]:
			return "loops"
		}
		return "unknown"
	}
	for _, p := range providers {
		rows := byProvider[p]
		pu := studioProviderUse{Provider: p, ProviderName: studioProviderName(p), InUse: []string{}, InUseBasis: "unknown", NextState: "unknown", Switch: studioProviderSwitch(p), Unknown: unknownBy[p], seen: map[string]time.Time{}, now: now}
		using := inUse[p]
		for _, i := range rows {
			if studioContainsInt(using, i) {
				out.Items[i].Use = studioUseInUse
				pu.InUse = append(pu.InUse, out.Items[i].ID)
				if at, ok := seenAt[i]; ok {
					pu.seen[out.Items[i].ID] = at
				}
			}
		}
		if i, ok := routerRow[p]; ok {
			pu.Router, pu.routerLoop, pu.routerAt = out.Items[i].ID, loopRow[i], switching.servingAt
		}
		if len(using) > 0 {
			pu.InUseBasis = basis(p)
			if p == "claude-code" && switching != nil && switching.On {
				pu.NextBasis = "router"
				if switching.router != nil {
					studioNextFromRouter(&pu, out.Items, rowOf, using, switching.router)
				} else {
					pu.NextState, pu.unknownWhy = "unknown", "the router has not said"
				}
			} else {
				pu.NextBasis = "order"
				studioNextFromReadings(&pu, out.Items, rows, using, now)
			}
			if pu.NextState == "account" {
				out.Items[rowOf[pu.Next]].Use = studioUseNext
			}
		}
		pu.NoLoops = loops.all && len(using) == 0 && len(pu.Unknown) == 0 && !studioProviderHasLoops(uses, p)
		pu.Text = studioProviderUseText(pu, out.Items, rowOf)
		out.Providers = append(out.Providers, pu)
	}
}

func studioNextFromReadings(pu *studioProviderUse, items []studioAccount, rows, using []int, now time.Time) {
	pu.NextState = "none"
	avoided := -1
	for _, i := range rows {
		if studioContainsInt(using, i) {
			continue
		}
		if items[i].held {
			pu.refused = append(pu.refused, items[i].ID)
			continue
		}
		switch studioAccountRoom(items[i], now) {
		case studioRoomUsedUp:
			pu.Skipped = append(pu.Skipped, items[i].ID)
			continue
		case studioRoomAvoided:
			if avoided < 0 {
				avoided = i
			}
			pu.passed = append(pu.passed, items[i].ID)
			continue
		case studioRoomUnknown:
			pu.NextState, pu.passed = "unknown", nil
			return
		case studioRoomModel:
			pu.NextState, pu.passed, pu.unknownWhy = "unknown", nil, "it depends on the model"
			return
		}
		pu.NextState, pu.Next = "account", items[i].ID
		return
	}
	if avoided >= 0 {
		pu.NextState, pu.Next, pu.passed = "account", items[avoided].ID, nil
		pu.nearlyFull = true
	}
}

func studioNextFromRouter(pu *studioProviderUse, items []studioAccount, rowOf map[string]int, using []int, rv *studioRouterView) {
	pu.NextState, pu.unknownWhy = "unknown", "the router has not said"
	if rv.nextState == "unknown" {
		pu.unknownWhy = "the router has not read the next account's login"
		return
	}
	if rv.nextState != "account" && rv.nextState != "none" {
		return
	}
	for _, h := range rv.order {
		if rv.model[h] {
			pu.unknownWhy = "it depends on the model"
			return
		}
		if _, ok := rowOf[h]; !ok {
			return
		}
	}
	inUse := map[string]bool{}
	for _, i := range using {
		inUse[items[i].ID] = true
	}
	if rv.nextState == "account" {
		i, ok := rowOf[rv.next]
		if !ok {
			return
		}
		if inUse[items[i].ID] {
			pu.unknownWhy = "the router would go to an account a loop is on"
			return
		}
	}
	for _, h := range rv.order {
		id := items[rowOf[h]].ID
		if inUse[id] {
			continue
		}
		if rv.nextState == "account" && id == items[rowOf[rv.next]].ID {
			pu.NextState, pu.Next = "account", id
			pu.nearlyFull = studioRouterRoom[rv.rooms[h]] == studioRoomAvoided
			return
		}
		if rv.held[h] {
			pu.held = append(pu.held, id)
			continue
		}
		switch studioRouterRoom[rv.rooms[h]] {
		case studioRoomUsedUp:
			pu.Skipped = append(pu.Skipped, id)
		case studioRoomPaused:
			pu.paused = append(pu.paused, id)
		case studioRoomAvoided:
			pu.passed = append(pu.passed, id)
		}
	}
	if rv.nextState == "none" {
		pu.NextState = "none"
		return
	}
	pu.Skipped, pu.paused, pu.passed, pu.held = nil, nil, nil, nil
}

func studioProviderUseText(pu studioProviderUse, items []studioAccount, rowOf map[string]int) string {
	label := func(id string) string {
		if i, ok := rowOf[id]; ok {
			return items[i].Label
		}
		return id
	}
	labels := func(ids []string) string {
		out := make([]string, 0, len(ids))
		for _, id := range ids {
			out = append(out, label(id))
		}
		return strings.Join(out, ", ")
	}
	if len(pu.InUse) == 0 {
		if pu.NoLoops {
			return "In use: no loop runs on it. Next: unknown."
		}
		if why := studioUnknownSummary(pu.Unknown); why != "" {
			return "In use: unknown (" + why + "). Next: unknown."
		}
		return "In use: unknown. Next: unknown."
	}
	parts := make([]string, 0, len(pu.InUse))
	for _, id := range pu.InUse {
		seen := ""
		if at, ok := pu.seen[id]; ok {
			seen = "seen " + dockAgo(pu.now, at)
		}
		switch {
		case id == pu.Router && pu.routerLoop && seen != "":
			parts = append(parts, label(id)+" (router, answered "+dockAgo(pu.now, pu.routerAt)+", and a loop "+seen+")")
		case id == pu.Router && pu.routerLoop:
			parts = append(parts, label(id)+" (router, answered "+dockAgo(pu.now, pu.routerAt)+", and a loop)")
		case id == pu.Router:
			parts = append(parts, label(id)+" (router, answered "+dockAgo(pu.now, pu.routerAt)+")")
		case seen != "":
			parts = append(parts, label(id)+" ("+seen+")")
		default:
			parts = append(parts, label(id))
		}
	}
	text := "In use: " + strings.Join(parts, ", ") + ". "
	var after []string
	if len(pu.Skipped) > 0 {
		after = append(after, "used-up "+labels(pu.Skipped))
	}
	if len(pu.paused) > 0 {
		after = append(after, "paused "+labels(pu.paused))
	}
	if len(pu.passed) > 0 {
		after = append(after, "nearly full "+labels(pu.passed))
	}
	if len(pu.held) > 0 {
		after = append(after, "login held "+labels(pu.held))
	}
	if len(pu.refused) > 0 {
		after = append(after, "held "+labels(pu.refused))
	}
	next := "Next: "
	if pu.NextBasis == "order" {
		next = "Next in order: "
	}
	switch pu.NextState {
	case "account":
		text += next + label(pu.Next)
		if pu.nearlyFull {
			text += " (nearly full)"
		}
		if len(after) > 0 {
			text += ", after " + strings.Join(after, ", ")
		}
		return text + "."
	case "none":
		var why []string
		if len(pu.Skipped) > 0 {
			why = append(why, labels(pu.Skipped)+" used up")
		}
		if len(pu.paused) > 0 {
			why = append(why, labels(pu.paused)+" paused")
		}
		if len(pu.held) > 0 {
			why = append(why, labels(pu.held)+" login held")
		}
		if len(pu.refused) > 0 {
			why = append(why, labels(pu.refused)+" held")
		}
		if len(why) > 0 {
			return text + next + "none; " + strings.Join(why, ", ") + "."
		}
		return text + next + "none" + "."
	}
	if pu.unknownWhy != "" {
		return text + next + "unknown, " + pu.unknownWhy + "."
	}
	return text + next + "unknown, no fresh reading" + "."
}

func studioContainsInt(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
