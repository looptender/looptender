package contextwindow

import (
	"fmt"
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
	yes, earlier := true, proposeNow.Add(-time.Hour)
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
	held := &Crossing{Threshold: 350_000, UsedTokens: 351_000, At: earlier}
	for _, c := range []struct {
		name      string
		in        ProposeInput
		propose   bool
		rule      string
		reason    string
		crossing  *Crossing
		textHas   string
		textLacks string
	}{
		{name: "key unset", in: ProposeInput{Supported: true, Reading: reported(900_000, 1_000_000), Crossing: held},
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
		{name: "one below", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: reported(349_999, 1_000_000)},
			rule: ProposeRuleThreshold, reason: BelowThreshold, textHas: "349,999 of 1,000,000 tokens used (reported by BB"},
		{name: "at the threshold", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: reported(350_000, 1_000_000)},
			propose: true, rule: ProposeRulePropose, reason: ProposeHandoff,
			crossing: &Crossing{Threshold: 350_000, UsedTokens: 350_000, At: proposeNow.Add(-time.Minute)},
			textHas:  "propose a handoff: 350,000 of 1,000,000 tokens used (reported by BB, 1m0s ago), at or above the 350,000-token threshold", textLacks: "verified"},
		{name: "estimated proposes, labelled", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: estimated},
			propose: true, rule: ProposeRulePropose, reason: ProposeHandoff,
			crossing: &Crossing{Threshold: 350_000, UsedTokens: 360_000, At: proposeNow.Add(-time.Minute)},
			textHas:  "propose a handoff: about 360,000 of 1,000,000 tokens used (estimated by BB, 1m0s ago)", textLacks: "verified"},
		{name: "reported is not called about", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: reported(360_000, 1_000_000)},
			propose: true, rule: ProposeRulePropose, reason: ProposeHandoff,
			crossing: &Crossing{Threshold: 350_000, UsedTokens: 360_000, At: proposeNow.Add(-time.Minute)},
			textHas:  "propose a handoff: 360,000 of 1,000,000 tokens used (reported by BB", textLacks: "about"},
		{name: "stale reading proposes nothing", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: stale},
			rule: ProposeRuleReading, reason: PastSafetyLimit, textHas: "over the 24h0m0s limit"},
		{name: "a reading at the age limit still proposes", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: lastFresh},
			propose: true, rule: ProposeRulePropose, reason: ProposeHandoff,
			crossing: &Crossing{Threshold: 350_000, UsedTokens: 360_000, At: proposeNow.Add(-SafetyLimit)}},
		{name: "once per crossing", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: reported(370_000, 1_000_000), Crossing: held},
			rule: ProposeRuleOnce, reason: AlreadyProposed, crossing: held, textHas: "not again until a reading at or below 315,000"},
		{name: "same reading asked again", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: reported(360_000, 1_000_000),
			Crossing: &Crossing{Threshold: 350_000, UsedTokens: 360_000, At: proposeNow.Add(-time.Minute)}},
			propose: true, rule: ProposeRulePropose, reason: ProposeHandoff, crossing: &Crossing{Threshold: 350_000, UsedTokens: 360_000, At: proposeNow.Add(-time.Minute)}},
		{name: "315,001 does not re-arm", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: reported(315_001, 1_000_000), Crossing: held},
			rule: ProposeRuleThreshold, reason: BelowThreshold, crossing: held, textHas: "not again until"},
		{name: "315,000 re-arms", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: reported(315_000, 1_000_000), Crossing: held},
			rule: ProposeRuleThreshold, reason: BelowThreshold, textLacks: "not again until"},
		{name: "314,999 re-arms", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: reported(314_999, 1_000_000), Crossing: held},
			rule: ProposeRuleThreshold, reason: BelowThreshold},
		{name: "another threshold's crossing is dropped", in: ProposeInput{Threshold: tokens(400_000), Supported: true, Reading: reported(410_000, 1_000_000), Crossing: held},
			propose: true, rule: ProposeRulePropose, reason: ProposeHandoff, crossing: &Crossing{Threshold: 400_000, UsedTokens: 410_000, At: proposeNow.Add(-time.Minute)}},
		{name: "beyond the window", in: ProposeInput{Threshold: tokens(350_000), Supported: true, Reading: reported(100_000, 200_000)},
			rule: ProposeRuleThreshold, reason: BelowThreshold, textHas: "will never be reached"},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.in.Now = proposeNow
			p := Propose(c.in)
			if p.Propose != c.propose || p.Rule != c.rule || p.Reason != c.reason {
				t.Fatalf("got propose=%v %s/%s, want %v %s/%s", p.Propose, p.Rule, p.Reason, c.propose, c.rule, c.reason)
			}
			if fmt.Sprint(p.Crossing) != fmt.Sprint(c.crossing) {
				t.Fatalf("crossing %+v, want %+v", p.Crossing, c.crossing)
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

// A run of readings proposes once per crossing: the first reading at or
// above proposes, the next ones do not, and only a reading at or below the
// re-arm level lets a later crossing propose again.
func TestProposeOncePerCrossing(t *testing.T) {
	var crossing *Crossing
	var got []bool
	for i, used := range []int64{300_000, 350_000, 380_000, 340_000, 315_001, 360_000, 314_999, 352_000, 390_000} {
		r := reported(used, 1_000_000)
		r.At = proposeNow.Add(time.Duration(i-20) * time.Minute)
		p := Propose(ProposeInput{Now: proposeNow, Threshold: tokens(350_000), Supported: true, Reading: r, Crossing: crossing})
		crossing = p.Crossing
		got = append(got, p.Propose)
	}
	want := []bool{false, true, false, false, false, false, false, true, false}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("proposed %v, want %v", got, want)
	}
}

// The re-arm level is 10% under the threshold.
func TestRearmLevel(t *testing.T) {
	for threshold, want := range map[int64]int64{350_000: 315_000, 20_000: 18_000, 100_000_000: 90_000_000} {
		if got := RearmLevel(threshold); got != want {
			t.Errorf("RearmLevel(%d) = %d, want %d", threshold, got, want)
		}
	}
}
