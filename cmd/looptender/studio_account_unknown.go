package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/looptender/looptender/internal/accountuse"
)

type studioLoopsRead struct {
	unknown []accountuse.LoopUse
	all     bool
}

func studioProviderHasLoops(uses []accountuse.AccountUse, provider string) bool {
	for _, u := range uses {
		if studioCanonicalProvider(u.Provider) != provider {
			continue
		}
		for _, l := range u.Loops {
			if l.Basis == accountuse.BasisStated || l.Basis == accountuse.BasisObserved {
				return true
			}
		}
	}
	return false
}

type studioUnknownLoop struct {
	Loop   string `json:"loop"`
	Reason string `json:"reason"`
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
}

var studioUnknownReasons = map[string][2]string{
	accountuse.ReasonBBReadPending:        {"reading BB", "Studio has started reading BB's settings in the background. Reload in a minute."},
	accountuse.ReasonBBUnreachable:        {"BB not read", "bb could not be run, or did not report exactly one machine, so BB's settings were not read."},
	accountuse.ReasonBBSettingsUnverified: {"BB settings unverified", "BB did not list this thread once, on the computer running Looptender and in an absolute folder, so its settings cannot be trusted."},
	"bb_login_variable":                   {"login variable in BB", "BB's settings name a variable that can choose the login."},
	"login_setting":                       {"login setting", "A settings file can choose the login, or could not be read."},
	"bb_settings_differ":                  {"BB disagrees", "The loop's record disagrees with BB's current settings."},
	"stated_route_invalid":                {"route invalid", "The account the loop states does not fit its route."},
	"stated_account_missing":              {"account missing", "The loop states an account the catalog no longer has."},
	"stale":                               {"observation too old", "The last observation of this loop's login is more than a day old, or dated in the future."},
	"no_entry":                            {"no saved account", "What was observed matches no saved account."},
	"record_unreadable":                   {"record unreadable", "The loop's account record could not be read."},
	"not_observed":                        {"not observed", "Nothing has recorded which login this loop uses."},
	"ambiguous":                           {"ambiguous", "More than one saved account matches what was observed."},
}

func studioUnknownLoopOf(lu accountuse.LoopUse) studioUnknownLoop {
	u := studioUnknownLoop{Loop: lu.Loop, Reason: lu.Reason, Label: lu.Reason}
	if u.Reason == "" {
		u.Reason, u.Label = "unknown", "unknown"
	}
	if words, ok := studioUnknownReasons[lu.Reason]; ok {
		u.Label, u.Detail = words[0], words[1]
	}
	return u
}

func studioUnknownByProvider(unknown []accountuse.LoopUse) map[string][]studioUnknownLoop {
	out := map[string][]studioUnknownLoop{}
	for _, lu := range unknown {
		p := studioCanonicalProvider(lu.Provider)
		if p == "" || lu.Loop == "" {
			continue
		}
		out[p] = append(out[p], studioUnknownLoopOf(lu))
	}
	for _, list := range out {
		sort.SliceStable(list, func(i, j int) bool { return list[i].Loop < list[j].Loop })
	}
	return out
}

func studioUnknownSummary(list []studioUnknownLoop) string {
	if len(list) == 0 {
		return ""
	}
	count := map[string]int{}
	var order []string
	for _, u := range list {
		if count[u.Label] == 0 {
			order = append(order, u.Label)
		}
		count[u.Label]++
	}
	parts := make([]string, 0, len(order))
	for _, label := range order {
		noun := "loops"
		if count[label] == 1 {
			noun = "loop"
		}
		parts = append(parts, fmt.Sprintf("%s: %d %s", label, count[label], noun))
	}
	return strings.Join(parts, "; ")
}
