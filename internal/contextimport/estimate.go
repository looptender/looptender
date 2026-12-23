package contextimport

import (
	"fmt"
	"math"
	"strconv"
	"time"
)

const MaxReadingAge = 24 * time.Hour

type EstimateState string

const (
	EstimateKnown   EstimateState = "estimated"
	EstimateUnknown EstimateState = "unknown"
)

type EstimateReason string

const (
	ReasonNoReading    EstimateReason = "no_context_size"
	ReasonNotReported  EstimateReason = "context_size_not_reported"
	ReasonReadingOld   EstimateReason = "context_size_too_old"
	ReasonMeteredPrice EstimateReason = "metered_price_unknown"
)

type SizeReading struct {
	UsedTokens   int64
	WindowTokens int64
	Estimated    bool
	At           time.Time
}

type UsageWindow struct {
	UsedPercent float64   `json:"usedPercent"`
	ReadAt      time.Time `json:"readAt"`
	ResetsAt    time.Time `json:"resetsAt"`
}

type EstimateFacts struct {
	Now         time.Time
	Reports     bool
	Metered     bool
	Reading     *SizeReading
	UsageWindow *UsageWindow
}

type CostEstimate struct {
	State         EstimateState  `json:"state"`
	Reason        EstimateReason `json:"reason,omitempty"`
	ContextTokens int64          `json:"contextTokens,omitempty"`
	WindowTokens  int64          `json:"windowTokens,omitempty"`
	SizeSource    string         `json:"sizeSource,omitempty"`
	ReadAt        *time.Time     `json:"readAt,omitempty"`
	UsageWindow   *UsageWindow   `json:"weeklyUsage,omitempty"`
	Text          string         `json:"text"`
}

func EstimateCost(f EstimateFacts) CostEstimate {
	out := CostEstimate{State: EstimateUnknown}
	if w := f.UsageWindow; w != nil && !f.Metered && usableWindow(*w, f.Now) {
		kept := *w
		out.UsageWindow = &kept
	}
	r := f.Reading
	switch {
	case f.Metered:
		out.Reason = ReasonMeteredPrice
	case !f.Reports:
		out.Reason = ReasonNotReported
	case r == nil || r.UsedTokens <= 0 || r.WindowTokens <= 0 || r.At.IsZero() || r.At.After(f.Now):
		out.Reason = ReasonNoReading
	case f.Now.Sub(r.At) > MaxReadingAge:
		out.Reason = ReasonReadingOld
	default:
		at := r.At.UTC()
		out.State, out.ContextTokens, out.WindowTokens, out.ReadAt = EstimateKnown, r.UsedTokens, r.WindowTokens, &at
		out.SizeSource = "reported"
		if r.Estimated {
			out.SizeSource = "estimated"
		}
	}
	out.Text = out.Describe("this conversation", f.Now)
	return out
}

func usableWindow(w UsageWindow, now time.Time) bool {
	return !math.IsNaN(w.UsedPercent) && w.UsedPercent >= 0 && w.UsedPercent <= 100 &&
		!w.ReadAt.IsZero() && !w.ReadAt.After(now) && now.Sub(w.ReadAt) <= MaxReadingAge && now.Before(w.ResetsAt)
}

func (c CostEstimate) Describe(conversation string, now time.Time) string {
	text := "about one ordinary turn of " + conversation + " on its current route. "
	switch c.Reason {
	case ReasonMeteredPrice:
		return text + "That route is metered, so the turn costs money. Estimate: unknown; Looptender has no price for it."
	case ReasonNotReported:
		text += "Estimate: unknown; this agent does not report the size of a conversation."
	case ReasonReadingOld:
		text += "Estimate: unknown; the last recorded size of the conversation is over a day old."
	case ReasonNoReading:
		text += "Estimate: unknown; there is no reading of the conversation's size."
	default:
		text += fmt.Sprintf("Estimate: each step of that turn reads about %s tokens of context (%s by BB, %s), and the turn writes at most %d KiB of proposals. This is usage, not money.",
			roundedTokens(c.ContextTokens), c.SizeSource, readingAge(now.Sub(*c.ReadAt)), MaxTotalBytes/1024)
	}
	if w := c.UsageWindow; w != nil {
		text += fmt.Sprintf(" The account's weekly usage was last read at %d%% (%s).", int(w.UsedPercent), readingAge(now.Sub(w.ReadAt)))
	}
	return text
}

func readingAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "read just now"
	case d < time.Hour:
		return fmt.Sprintf("read %d min ago", int(d/time.Minute))
	}
	return fmt.Sprintf("read %d h ago", int(d/time.Hour))
}

func roundedTokens(n int64) string {
	unit := int64(1)
	for n/unit >= 100 {
		unit *= 10
	}
	s := strconv.FormatInt((n+unit/2)/unit*unit, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
