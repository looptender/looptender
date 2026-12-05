package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// savingsHedges are the words that mark a clause about savings or
// consumption as unmeasured or unavailable.
var savingsHedges = []string{"unavailable", "unknown", "unmeasured", "not ", "no ", "do not", "does not"}

// unsupportedSavingClaim reports a clause that names a saving, or a
// consumption effect, without saying it is unmeasured or unavailable. An
// estimate names what it estimates instead of calling it a saving. Clauses
// are split at sentence, colon and semicolon boundaries.
func unsupportedSavingClaim(text string) string {
	for _, clause := range regexp.MustCompile(`[.;:]\s`).Split(text, -1) {
		l := strings.ToLower(clause)
		if !strings.Contains(l, "saving") && !strings.Contains(l, "grows more slowly") && !strings.Contains(l, "fewer tokens") && !strings.Contains(l, "less usage") {
			continue
		}
		hedged := false
		for _, h := range savingsHedges {
			if strings.Contains(l, h) {
				hedged = true
				break
			}
		}
		if !hedged {
			return clause
		}
	}
	return ""
}

func TestUnsupportedSavingClaimControls(t *testing.T) {
	for _, bad := range []string{
		"savings:   last 7 UTC days, measured from looptender's records",
		"Estimated savings against a baseline",
		"Withholding a wake keeps a turn out of the conversation, so the conversation grows more slowly.",
	} {
		if unsupportedSavingClaim(bad) == "" {
			t.Errorf("control not caught: %q", bad)
		}
	}
	for _, ok := range []string{
		"token savings unavailable; context size and withheld checks do not measure token consumption",
		"Subscription quota savings are unknown.",
		"Withheld checks count occasions when looptender sent nothing to an idle session.",
	} {
		if c := unsupportedSavingClaim(ok); c != "" {
			t.Errorf("hedged text flagged: %q", c)
		}
	}
}

// status prints its savings block from savingsLines; no line may claim a
// measured saving.
func TestStatusSavingsLinesClaimNoMeasuredSaving(t *testing.T) {
	var s savingsStatus
	s.Period.Days = savingsDays
	s.Estimate.Text = "token savings unavailable; context size and withheld checks do not measure token consumption or subscription allowance; cache reuse and provider accounting are unknown"
	lines := savingsLines(s)
	if want := "counts:    last 7 UTC days, from looptender's records; not measured savings; diagnostic only, no decision uses it"; lines[0] != want {
		t.Fatalf("header %q, want %q", lines[0], want)
	}
	for _, l := range lines {
		if c := unsupportedSavingClaim(l); c != "" {
			t.Errorf("status line claims an unmeasured saving: %q", c)
		}
	}
}

// The Usage page's fixed wording and its headings in dock.js.
func TestUsagePageClaimsNoUnmeasuredSaving(t *testing.T) {
	texts := append(append([]string{}, dockUsageContext...), dockUsageLede, dockUsageMechanism, dockUsageChat)
	js, err := os.ReadFile("dockui/dock.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(js)
	start := strings.Index(src, `"Measured usage trend"`)
	end := strings.Index(src, `"Context window"`)
	if start < 0 || end < start {
		t.Fatal("Usage page measurement block not found in dock.js")
	}
	for _, m := range regexp.MustCompile(`"([^"\\]*)"`).FindAllStringSubmatch(src[start:end], -1) {
		texts = append(texts, m[1])
	}
	if !strings.Contains(src[start:end], `"Estimated token difference against a stated baseline"`) {
		t.Error("estimate heading does not say it is an estimate against a stated baseline")
	}
	for _, s := range texts {
		if c := unsupportedSavingClaim(s); c != "" {
			t.Errorf("Usage page claims an unmeasured saving: %q", c)
		}
	}
}
