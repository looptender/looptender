package main

import (
	"context"
	"fmt"
	"time"
)

const routerDirectNow = "To send sessions direct now, run this yourself, in Terminal: looptender router off"

type routerSummary struct {
	Directory    string `json:"directory"`
	Answering    bool   `json:"answering"`
	Enabled      bool   `json:"enabled"`
	PointedCount int    `json:"pointedCount"`
	Service      string `json:"service,omitempty"`
	DirectCount  int    `json:"directCount,omitempty"`
	directAt     time.Time
	path         string
}

type foreignFront struct{ problem, fix string }

func (f foreignFront) text() string { return f.problem + ". " + f.fix }

func routerDirectText(n int) string {
	what := "1 settings file was"
	if n != 1 {
		what = fmt.Sprintf("%d settings files were", n)
	}
	return "The account router's front could not be used, so " + what + " pointed back at the provider. Sessions using it go direct on their own login and are not switched at a limit"
}

func routerNotices(s *routerSummary) []panelNotice {
	if s == nil || s.DirectCount == 0 {
		return nil
	}
	return []panelNotice{{ID: noticeID(noticeHost, "computer", s.directAt, "router_front_gone"), Kind: noticeHost, Severity: sevHigh, Since: s.directAt,
		Text: routerDirectText(s.DirectCount) + " until a person turns switching off and on again.", Group: noticeHost + ".router_front_gone",
		GroupText: "The account router's front could not be used, so sessions go direct."}}
}

func doctorRouter(ctx context.Context, r *doctorReport, dir string, offline bool) {
	var found pointerCheckResult
	if !offline {
		found = observeRouterPointers(ctx, dir)
	} else if f, ok := plainServiceFront(dir); ok {
		found.Foreign = append(found.Foreign, f)
	}
	s, configured := readRouterSummary(ctx, dir, offline)
	if !configured {
		return
	}
	r.Router = &s
	problem, command := routerServiceAdvice(s.path, s.Service)
	if problem == "" {
		found.Problems = append(found.Silent, found.Problems...)
	}
	for _, p := range found.Problems {
		r.add("router.front", "warning", "Account router: "+p+".", "Inspect with `looptender router service status`. "+routerDirectNow)
	}
	for _, f := range found.Foreign {
		r.add("router.front", "warning", "Account router: "+f.problem+".", f.fix+".")
	}
	if s.DirectCount > 0 {
		fix := "See each file and the command that points it at the router again with `looptender router status`."
		if command != "" {
			fix = "First run this yourself, in Terminal: " + command + ". " + fix
		}
		r.add("router.pointer", "warning", routerDirectText(s.DirectCount)+".", fix)
		if s.PointedCount == 0 {
			return
		}
	}
	if !s.Enabled && s.PointedCount == 0 {
		return
	}
	svc := s.Service
	if svc == "" {
		svc = "unavailable"
	}
	if s.Answering && s.Service == serviceLoadedUntilRestart && problem != "" {
		r.add("router", "warning", fmt.Sprintf("Account router is enabled (%d pointed) and answering, but its service was %s. Pointed sessions get connection refused while it is not running.", s.PointedCount, problem), "Run this yourself, in Terminal: "+command)
		return
	}
	if !s.Answering && problem != "" {
		r.add("router", "warning", fmt.Sprintf("Account router is enabled (%d pointed) but its service is %s. Pointed sessions get connection refused until it runs.", s.PointedCount, problem), "Run this yourself, in Terminal: "+command+". "+routerDirectNow)
		return
	}
	if s.Answering {
		r.add("router", "ok", fmt.Sprintf("Account router is enabled (%d pointed) and its channel socket is answering (service: %s).", s.PointedCount, svc), "")
		return
	}
	r.add("router", "warning", fmt.Sprintf("Account router is enabled (%d pointed) but its channel socket is not answering (service: %s).", s.PointedCount, svc), "Inspect with `looptender router status`, start it with `looptender router run` or `looptender router service install`, or restore pointed settings with `looptender router off`.")
}
