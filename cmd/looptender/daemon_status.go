package main

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/state"
)

type daemonStatus struct {
	processID              int
	invocationID           string
	ConfigUnavailableSince *time.Time `json:"configUnavailableSince,omitempty"`
	State                  string     `json:"state"`
	Message                string     `json:"message"`
	Phase                  string     `json:"phase,omitempty"`
	StartedAt              *time.Time `json:"startedAt,omitempty"`
	BuildStartedAt         *time.Time `json:"buildStartedAt,omitempty"`
	ObservedAt             *time.Time `json:"observedAt,omitempty"`
	NextCheckAt            *time.Time `json:"nextCheckAt,omitempty"`
	LastPassAt             *time.Time `json:"lastPassAt,omitempty"`
	LastPassStartedAt      *time.Time `json:"lastPassStartedAt,omitempty"`
	NextCheck              string     `json:"nextCheck"`
	CheckedBy              string     `json:"checkedBy,omitempty"`
	Cadence                string     `json:"cadence,omitempty"`
	BinaryComparison       string     `json:"binaryComparison"`
	version                string
	inheritedBilling       []string
	billingRecorded        bool
	claudeFolder           *daemoninfo.ClaudeFolder
	DryRun                 bool   `json:"dryRun"`
	Adoption               string `json:"adoption,omitempty"`
}

func inspectDaemon(ctx context.Context, dir, current string, offline bool) daemonStatus {
	d := daemonStatus{State: "unavailable", Message: "The daemon endpoint could not be verified. External schedulers and older daemons are not inspected.", NextCheck: unknownNextCheck, BinaryComparison: "unknown"}
	if offline {
		d.State, d.Message = "skipped", "Live daemon query skipped in offline mode; external schedulers are not inspected."
		return d
	}
	s, err := daemoninfo.Query(ctx, dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-time.After(250 * time.Millisecond):
			s, err = daemoninfo.Query(ctx, dir)
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		d.State, d.Message = "not_recorded", "No daemon endpoint is recorded. This does not rule out an external scheduler or an older daemon."
		return d
	}
	if err != nil {
		return d
	}
	d.processID, d.invocationID = s.ProcessID, s.InvocationID
	d.State, d.Message = "responsive", "A looptender daemon answered a fresh local challenge. This does not establish agent health or future execution."
	d.BuildStartedAt = s.BuildStartedAt
	d.Phase, d.StartedAt, d.ObservedAt, d.NextCheckAt, d.LastPassAt, d.LastPassStartedAt, d.DryRun = s.Phase, &s.StartedAt, &s.ObservedAt, s.NextCheckAt, s.LastPassAt, s.LastPassStartedAt, s.DryRun
	d.BinaryComparison = compareCheckVersion(&state.Check{Version: s.Version}, current)
	d.version = dockBuildLabel(s.Version)
	d.Adoption = s.Adoption
	if s.InheritedBilling != nil {
		d.inheritedBilling, d.billingRecorded = s.InheritedBilling.Names, true
	}
	d.claudeFolder = s.ClaudeFolder
	d.NextCheck = "check in progress; the next interval starts after this pass finishes"
	if s.Phase == "waiting" && s.NextCheckAt != nil {
		d.NextCheck = "normally due " + s.NextCheckAt.UTC().Format(time.RFC3339) + "; control changes can trigger an earlier check"
	}
	if s.ConfigUnavailableSince != nil {
		d.ConfigUnavailableSince = s.ConfigUnavailableSince
		d.Message = "The daemon cannot load its configuration file since " + s.ConfigUnavailableSince.UTC().Format(time.RFC3339) + "; ordinary checks are stopped. A saved stop may use the last configuration read."
		d.NextCheck = "ordinary checks wait for a readable, valid configuration file"
	}
	return d
}
