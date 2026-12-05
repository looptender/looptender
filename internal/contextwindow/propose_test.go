package contextwindow

import (
	"strings"
	"testing"
	"time"
)

var proposeNow = time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)

func proposeSpan(d time.Duration) string { return d.String() }

// reported is a reading BB did not mark as an estimate, taken a minute ago.
func reported(used, window int64) *Reading {
	f := false
	return &Reading{UsedTokens: used, WindowTokens: window, Estimated: &f, At: proposeNow.Add(-time.Minute)}
}

func tokens(n int64) *int64 { return &n }

// One row per rule. Each row fails if the rule it names is removed.
func TestPropose(t *testing.T) {
	yes := true
	estimated := reported(360_000, 1_000_000)
	estimated.Estimated = &yes
	noFlag := reported(360_000, 1_000_000)
	noFlag.Estimated = nil
	malformed := reported(360_000, 1_000_000)
	malformed.Malformed = true
	future := reported(360_000, 1_000_000)
	future.At = proposeNow.Add(time.Minute)
	stale := reported(360_000, 1_000_000)
	stale.At = proposeNow.Add(-SafetyLimit - time.Second)
	lastFresh := reported(360_000, 1_000_000)
	lastFresh.At = proposeNow.Add(-SafetyLimit)
	for _, c := range []struct {
		name      string
		in        ProposeInput
		propose   bool
		rule      string
		reason    string
		textHas   string
		textLacks string
	}{
		{name: "key unset", in: ProposeInput{Supported: true, Reading: reported(900_000, 1_000_000)},
			rule: ProposeRuleConfiguration, reason: NotConfigured, textHas: "not configured"},
		{name: "not supported", in: ProposeInput{Threshold: tokens(350_000), Reading: reported(360_000, 1_000_000)},
			rule: ProposeRuleReading, reason: NotSupported, textHas: "reports no context window size"},
		{name: "no reading", in: ProposeInput{Threshold: tokens(350_000), Supported: true},
			rule: ProposeRuleReading, reason: NoReading, textHas: "no context window reading is recorded"},
		{name: "malformed reading", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: malformed},
			rule: ProposeRuleReading, reason: MalformedReading},
		{name: "reading from the future", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: future},
			rule: ProposeRuleReading, reason: MalformedReading},
		{name: "zero window", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: reported(360_000, 0)},
			rule: ProposeRuleReading, reason: MalformedReading},
		{name: "estimate flag missing", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: noFlag},
			rule: ProposeRuleReading, reason: EstimateFlagMissing},
		{name: "stale reading proposes nothing", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: stale},
			rule: ProposeRuleReading, reason: PastSafetyLimit, textHas: "over the 24h0m0s limit"},
		{name: "a reading at the age limit still proposes", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: lastFresh},
			propose: true, rule: ProposeRulePropose, reason: ProposeHandoff},
		{name: "one below", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: reported(349_999, 1_000_000)},
			rule: ProposeRuleThreshold, reason: BelowThreshold, textHas: "349,999 of 1,000,000 tokens used (reported by BB"},
		{name: "at the threshold", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: reported(350_000, 1_000_000)},
			propose: true, rule: ProposeRulePropose, reason: ProposeHandoff,
			textHas: "propose a handoff: 350,000 of 1,000,000 tokens used (reported by BB, 1m0s ago), at or above the 350,000-token threshold", textLacks: "about"},
		{name: "estimated proposes, labelled", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: estimated},
			propose: true, rule: ProposeRulePropose, reason: ProposeHandoff,
			textHas: "propose a handoff: about 360,000 of 1,000,000 tokens used (estimated by BB, 1m0s ago)", textLacks: "verified"},
		{name: "beyond the window", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: reported(100_000, 200_000)},
			rule: ProposeRuleThreshold, reason: BelowThreshold, textHas: "will never be reached"},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.in.Now = proposeNow
			p := Propose(c.in)
			if p.Propose != c.propose || p.Rule != c.rule || p.Reason != c.reason {
				t.Fatalf("got propose=%v %s/%s, want %v %s/%s", p.Propose, p.Rule, p.Reason, c.propose, c.rule, c.reason)
			}
			text := p.Text(proposeSpan, proposeNow)
			if c.textHas != "" && !strings.Contains(text, c.textHas) {
				t.Errorf("text %q lacks %q", text, c.textHas)
			}
			if c.textLacks != "" && strings.Contains(text, c.textLacks) {
				t.Errorf("text %q has %q", text, c.textLacks)
			}
		})
	}
}

// The proposal keeps no state: the same input gives the same answer
// however often it is asked, and every reading at or above proposes.
func TestProposeIsStateless(t *testing.T) {
	for i := 0; i < 3; i++ {
		if p := Propose(ProposeInput{Now: proposeNow, Threshold: tokens(350_000), Supported: true, Reading: reported(380_000, 1_000_000)}); !p.Propose {
			t.Fatalf("ask %d: %+v", i, p)
		}
	}
}
