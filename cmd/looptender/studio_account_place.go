package main

import (
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accountuse"
)

const (
	studioUseInUse = "in_use"
	studioUseNext  = "next"

	studioServingFresh = time.Hour
)

type studioProviderUse struct {
	Provider     string   `json:"provider"`
	ProviderName string   `json:"providerName"`
	InUse        []string `json:"inUse"`
	InUseBasis   string   `json:"inUseBasis"`
	Router       string   `json:"servedByRouter,omitempty"`
	Next         string   `json:"next,omitempty"`
	NextState    string   `json:"nextState"`
	Skipped      []string `json:"skipped,omitempty"`
	Text         string   `json:"text"`
	routerLoop   bool
}

type studioRoom int

const (
	studioRoomUnknown studioRoom = iota
	studioRoomYes
	studioRoomUsedUp
)

func studioAccountRoom(a studioAccount) studioRoom {
	if a.State != "reported" || a.Stale || len(a.Windows) == 0 {
		return studioRoomUnknown
	}
	for _, w := range a.Windows {
		if w.Ended {
			continue
		}
		if w.UsedPercent == nil {
			return studioRoomUnknown
		}
		if *w.UsedPercent >= 100 {
			return studioRoomUsedUp
		}
	}
	return studioRoomYes
}

func studioPlaceAccounts(out *studioAccounts, uses []accountuse.AccountUse, switching *studioSwitching, now time.Time) {
	rowOf := map[string]int{}
	var providers []string
	byProvider := map[string][]int{}
	for i, a := range out.Items {
		rowOf[a.ID] = i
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
		pu := studioProviderUse{Provider: p, ProviderName: studioProviderName(p), InUse: []string{}, InUseBasis: "unknown", NextState: "unknown"}
		using := inUse[p]
		for _, i := range rows {
			if studioContainsInt(using, i) {
				out.Items[i].Use = studioUseInUse
				pu.InUse = append(pu.InUse, out.Items[i].ID)
			}
		}
		if i, ok := routerRow[p]; ok {
			pu.Router, pu.routerLoop = out.Items[i].ID, loopRow[i]
		}
		if len(using) > 0 {
			pu.InUseBasis = basis(p)
			pu.NextState = "none"
			for _, i := range rows {
				if studioContainsInt(using, i) {
					continue
				}
				room := studioAccountRoom(out.Items[i])
				if room == studioRoomUsedUp {
					pu.Skipped = append(pu.Skipped, out.Items[i].ID)
					continue
				}
				if room == studioRoomUnknown {
					pu.NextState = "unknown"
					break
				}
				pu.NextState = "account"
				pu.Next = out.Items[i].ID
				out.Items[i].Use = studioUseNext
				break
			}
		}
		pu.Text = studioProviderUseText(pu, out.Items, rowOf)
		out.Providers = append(out.Providers, pu)
	}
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
		return "In use: unknown. Next: unknown."
	}
	parts := make([]string, 0, len(pu.InUse))
	for _, id := range pu.InUse {
		switch {
		case id == pu.Router && pu.routerLoop:
			parts = append(parts, label(id)+" (router, and a loop)")
		case id == pu.Router:
			parts = append(parts, label(id)+" (router)")
		default:
			parts = append(parts, label(id))
		}
	}
	text := "In use: " + strings.Join(parts, ", ") + ". "
	switch pu.NextState {
	case "account":
		text += "Next: " + label(pu.Next)
		if len(pu.Skipped) > 0 {
			text += ", after used-up " + labels(pu.Skipped)
		}
		return text + "."
	case "none":
		if len(pu.Skipped) > 0 {
			return text + "Next: none; " + labels(pu.Skipped) + " used up."
		}
		return text + "Next: none."
	}
	return text + "Next: unknown, no fresh reading."
}

func studioContainsInt(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
