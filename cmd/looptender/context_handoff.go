package main

import (
	"fmt"
	"io"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/contextwindow"
	"github.com/looptender/looptender/internal/state"
)

const contextHandoffVersion = 1

type contextHandoff struct {
	Version         int        `json:"version"`
	StatusOnly      bool       `json:"statusOnly"`
	Configured      bool       `json:"configured"`
	Propose         bool       `json:"propose"`
	Rule            string     `json:"rule"`
	Reason          string     `json:"reason"`
	ThresholdTokens int64      `json:"thresholdTokens,omitempty"`
	RearmAtTokens   int64      `json:"rearmAtTokens,omitempty"`
	UsedTokens      int64      `json:"usedTokens,omitempty"`
	WindowTokens    int64      `json:"windowTokens,omitempty"`
	Estimated       *bool      `json:"estimated,omitempty"`
	ReadingAt       *time.Time `json:"readingAt,omitempty"`
	ProposedAt      *time.Time `json:"proposedAt,omitempty"`
	BeyondWindow    bool       `json:"beyondWindow,omitempty"`
	Host            string     `json:"host,omitempty"`
	HostCompaction  string     `json:"hostCompaction,omitempty"`
	Text            string     `json:"text"`
}

var hostCompaction = contextwindow.HostCompaction

const contextHandoffNote = "status only: looptender starts, sends, moves and holds nothing because of it"

func contextHandoffOf(cfg *config.Config, st state.File, now time.Time) contextHandoff {
	target := st.Target()
	in := contextwindow.ProposeInput{Now: now, Threshold: cfg.Loop.ContextWindowProposeAt(), Supported: activeBB(cfg, target) != nil}
	if r := st.Context; r != nil && r.Target == target {
		estimated := r.Latest.Estimated
		in.Reading = &contextwindow.Reading{UsedTokens: r.Latest.UsedTokens, WindowTokens: r.Latest.WindowTokens, Estimated: &estimated, At: r.Latest.At,
			Malformed: r.Version != state.ContextVersion}
		in.Host, in.Compaction = r.Latest.Provider, hostCompaction(r.Latest.Provider)
		if h := r.HandoffProposed; h != nil {
			in.Crossing = &contextwindow.Crossing{Threshold: h.Threshold, UsedTokens: h.UsedTokens, At: h.At}
		}
	}
	p := contextwindow.Propose(in)
	out := contextHandoff{Version: contextHandoffVersion, StatusOnly: true, Configured: in.Threshold != nil,
		Propose: p.Propose, Rule: p.Rule, Reason: p.Reason, Text: p.Text(usageSpan, now)}
	if !out.Configured {
		return out
	}
	out.ThresholdTokens, out.RearmAtTokens, out.BeyondWindow = p.Threshold, p.RearmBelow, p.BeyondWindow
	if !p.ReadingAt.IsZero() {
		at := p.ReadingAt.UTC()
		out.Host, out.HostCompaction = p.Host, p.Compaction
		out.UsedTokens, out.WindowTokens, out.Estimated, out.ReadingAt = p.UsedTokens, p.Window, p.Estimated, &at
	}
	if p.Crossing != nil {
		at := p.Crossing.At.UTC()
		out.ProposedAt = &at
	}
	out.Text = "context handoff: " + out.Text + "; " + contextHandoffNote
	return out
}

func printContextHandoff(w io.Writer, c contextHandoff) {
	if c.Configured {
		fmt.Fprintln(w, c.Text)
	}
}
