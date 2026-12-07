package main

import (
	"context"
	"fmt"
)

type routerSummary struct {
	Directory    string `json:"directory"`
	Answering    bool   `json:"answering"`
	Enabled      bool   `json:"enabled"`
	PointedCount int    `json:"pointedCount"`
	Service      string `json:"service,omitempty"`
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
	if s.Answering {
		r.add("router", "ok", fmt.Sprintf("Account router is enabled (%d pointed) and its channel socket is answering (service: %s).", s.PointedCount, svc), "")
		return
	}
	r.add("router", "warning", fmt.Sprintf("Account router is enabled (%d pointed) but its channel socket is not answering (service: %s).", s.PointedCount, svc), "Inspect with `looptender router status`, start it with `looptender router run` or `looptender router service install`, or restore pointed settings with `looptender router off`.")
}
