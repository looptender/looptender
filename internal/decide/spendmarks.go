package decide

import "fmt"

const (
	PriceListed      = "list"
	PriceGuessed     = "guessed"
	PriceNotReported = "not_reported"
)

const (
	CountedFirstTurn         = "first_turn"
	CountedDifference        = "difference"
	CountedVersionNotChecked = "full_version_not_checked"
	CountedTotalNotConfirmed = "full_total_not_confirmed"
)

const (
	NoUsage           = "no_usage"
	NoUsageAfterError = "no_usage_after_error"
)

func NoUsageText(code string) string {
	switch code {
	case "":
		return ""
	case NoUsageAfterError:
		return "the turn ended in an error after doing work, and the endpoint reported no usage for it"
	}
	return "the endpoint reported no usage for this turn"
}

type SpendMarks struct {
	PriceGuessed      int
	PriceNotReported  int
	VersionNotChecked int
	TotalNotConfirmed int
}

func MarkSpend(cost float64, basis, counted string) SpendMarks {
	var m SpendMarks
	switch basis {
	case PriceListed:
	case PriceGuessed:
		m.PriceGuessed = 1
	default:
		m.PriceNotReported = 1
	}
	if cost == 0 {
		return m
	}
	switch counted {
	case CountedFirstTurn, CountedDifference:
	case CountedVersionNotChecked:
		m.VersionNotChecked = 1
	default:
		m.TotalNotConfirmed = 1
	}
	return m
}

func (m SpendMarks) Add(o SpendMarks) SpendMarks {
	m.PriceGuessed += o.PriceGuessed
	m.PriceNotReported += o.PriceNotReported
	m.VersionNotChecked += o.VersionNotChecked
	m.TotalNotConfirmed += o.TotalNotConfirmed
	return m
}

func (m SpendMarks) MayBeUnder() bool { return m.PriceGuessed+m.PriceNotReported > 0 }

func (m SpendMarks) MayBeOver() bool { return m.VersionNotChecked+m.TotalNotConfirmed > 0 }

func SpendMarkNames(basis, counted string) (string, string) {
	if basis == "" {
		basis = PriceNotReported
	}
	if counted == "" {
		counted = CountedTotalNotConfirmed
	}
	return basis, counted
}

var spendMarkTexts = []struct {
	count func(SpendMarks) int
	text  string
}{
	{func(m SpendMarks) int { return m.PriceGuessed }, "priced by guess (may be under the real bill)"},
	{func(m SpendMarks) int { return m.PriceNotReported }, "with no price basis reported (may be under the real bill)"},
	{func(m SpendMarks) int { return m.VersionNotChecked }, "counted in full, version not checked"},
	{func(m SpendMarks) int { return m.TotalNotConfirmed }, "counted in full, running total not confirmed"},
}

func (m SpendMarks) Text() string {
	out := ""
	for _, t := range spendMarkTexts {
		out += TurnsText(t.count(m), t.text)
	}
	return out
}

func (m SpendMarks) TurnText() string {
	out := ""
	for _, t := range spendMarkTexts {
		if t.count(m) > 0 {
			out += ", " + t.text
		}
	}
	return out
}

func TurnsText(n int, what string) string {
	switch {
	case n < 1:
		return ""
	case n == 1:
		return ", 1 turn " + what
	}
	return fmt.Sprintf(", %d turns %s", n, what)
}
