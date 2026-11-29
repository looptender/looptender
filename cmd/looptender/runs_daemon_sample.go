package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/looptender/looptender/internal/daemoninfo"
)

const runsDaemonSampleLimit = "Opt-in cooperative daemon acquisition is an authenticated local-user sample of cooperating code, not a kernel holder, actor permission, blocking run or current-at-render guarantee. Run references remain unavailable. Endpoint content reads may update filesystem access time; no file is repaired or written."

type runsDaemonSample struct {
	Availability string     `json:"availability"`
	Reason       string     `json:"reason"`
	SampledAt    *time.Time `json:"sampledAt,omitempty"`
	RunReference string     `json:"runReference"`
}

func readRunsDaemonSample(ctx context.Context, dir string) *runsDaemonSample {
	result := &runsDaemonSample{Availability: "unavailable", Reason: "cooperative_sample_unavailable", RunReference: "unavailable"}
	if dir == "" {
		return result
	}
	sample, err := daemoninfo.QueryLease(ctx, dir)
	if err == nil {
		result.Availability = "sampled"
		result.Reason = "cooperating_exclusive_daemon_acquisition"
		result.SampledAt = &sample.SampledAt
	}
	return result
}
func printRunsDaemonSample(w io.Writer, s runsDaemonSample) {
	fmt.Fprintf(w, "cooperative daemon acquisition: %s (%s)", s.Availability, s.Reason)
	if s.SampledAt != nil {
		fmt.Fprintf(w, "; sampled at %s", s.SampledAt.Format(time.RFC3339Nano))
	}
	fmt.Fprintln(w, "; run reference unavailable; not a kernel holder or blocking run")
}
