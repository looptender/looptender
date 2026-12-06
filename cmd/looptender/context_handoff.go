package main

import (
	"fmt"
	"io"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/contextwindow"
	"github.com/looptender/looptender/internal/state"
)

// contextHandoffVersion is the layout of the contextHandoff object.
const contextHandoffVersion = 1

// contextHandoff is whether the active target's latest context reading
// proposes handing the conversation off, against the loop's
// propose_handoff_at_tokens. It is shown in status only: nothing decides,
// sends, starts a conversation, transfers ownership or holds because of
// it. status --json leaves it out for a loop without the key, so such a
// loop's output is unchanged; contextHandoffOf still answers Configured
// false, rule configuration, reason not_configured for one.
type contextHandoff struct {
	Version    int    `json:"version"`
	StatusOnly bool   `json:"statusOnly"`
	Configured bool   `json:"configured"`
	Propose    bool   `json:"propose"`
	Rule       string `json:"rule"`
	Reason     string `json:"reason"`
	// ThresholdTokens is propose_handoff_at_tokens; RearmAtTokens the
	// reading at or below which a later crossing proposes again.
	ThresholdTokens int64 `json:"thresholdTokens,omitempty"`
	RearmAtTokens   int64 `json:"rearmAtTokens,omitempty"`
	// The reading the proposal used, when it got that far. Estimated is
	// BB's flag on it: an estimate is never shown as a measurement.
	UsedTokens   int64      `json:"usedTokens,omitempty"`
	WindowTokens int64      `json:"windowTokens,omitempty"`
	Estimated    *bool      `json:"estimated,omitempty"`
	ReadingAt    *time.Time `json:"readingAt,omitempty"`
	// ProposedAt is the reading that first crossed the threshold, while
	// the proposal is outstanding.
	ProposedAt *time.Time `json:"proposedAt,omitempty"`
	// BeyondWindow: the threshold is above the reading's window, so this
	// conversation will never reach it.
	BeyondWindow bool   `json:"beyondWindow,omitempty"`
	Text         string `json:"text"`
}

// contextHandoffNote marks every configured line as status only.
const contextHandoffNote = "status only: looptender starts, sends, moves and holds nothing because of it"

// contextHandoffOf runs contextwindow.Propose on the recorded state only:
// the active target's latest context reading and the proposal recorded on
// it. It runs no command and writes nothing.
func contextHandoffOf(cfg *config.Config, st state.File, now time.Time) contextHandoff {
	target := st.Target()
	in := contextwindow.ProposeInput{Now: now, Threshold: cfg.Loop.ContextWindowProposeAt(), Supported: activeBB(cfg, target) != nil}
	if r := st.Context; r != nil && r.Target == target {
		estimated := r.Latest.Estimated
		in.Reading = &contextwindow.Reading{UsedTokens: r.Latest.UsedTokens, WindowTokens: r.Latest.WindowTokens, Estimated: &estimated, At: r.Latest.At,
			Malformed: r.Version != state.ContextVersion}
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
		out.UsedTokens, out.WindowTokens, out.Estimated, out.ReadingAt = p.UsedTokens, p.Window, p.Estimated, &at
	}
	if p.Crossing != nil {
		at := p.Crossing.At.UTC()
		out.ProposedAt = &at
	}
	out.Text = "context handoff: " + out.Text + "; " + contextHandoffNote
	return out
}

// printContextHandoff prints the line for a configured loop and nothing for
// one without the key.
func printContextHandoff(w io.Writer, c contextHandoff) {
	if c.Configured {
		fmt.Fprintln(w, c.Text)
	}
}
