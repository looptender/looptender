package main

import (
	"context"
	"fmt"
)

type routerSummary struct {
	Directory    string   `json:"directory"`
	Answering    bool     `json:"answering"`
	Enabled      bool     `json:"enabled"`
	PointedCount int      `json:"pointedCount"`
	Service      string   `json:"service,omitempty"`
	BBCodex      int      `json:"bbCodexFolders,omitempty"`
	Failing      bool     `json:"failing,omitempty"`
	Notes        []string `json:"notes,omitempty"`
}

func doctorRouter(ctx context.Context, r *doctorReport, dir string, offline bool) {
	s, configured := readRouterSummary(ctx, dir, offline)
	if !configured {
		return
	}
	r.Router = &s
	if !s.Enabled && s.PointedCount == 0 {
		return
	}
	svc := s.Service
	if svc == "" {
		svc = "unavailable"
	}
	if s.Failing {
		r.add("router", "warning", fmt.Sprintf("Account router: BB's Codex threads in %d prepared folder(s) are failing now, because the router's front does not answer.", s.BBCodex), "Check and repair the front with `looptender router service status`, or run `looptender router off`, which needs no front.")
		return
	}
	if s.Answering {
		r.add("router", "ok", fmt.Sprintf("Account router is enabled (%d pointed) and its channel socket is answering (service: %s).", s.PointedCount, svc), "")
		return
	}
	r.add("router", "warning", fmt.Sprintf("Account router is enabled (%d pointed) but its channel socket is not answering (service: %s).", s.PointedCount, svc), "Inspect with `looptender router status`, start it with `looptender router run` or `looptender router service install`, or restore pointed settings with `looptender router off`.")
}
