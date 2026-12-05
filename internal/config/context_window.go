package config

import (
	"fmt"
	"math"

	"gopkg.in/yaml.v3"
)

// ContextWindow holds a loop's context window settings: the
// context-threshold reset preview and the handoff proposal threshold. This
// build acts on neither: status says what each would do, and nothing reads
// them to decide, send or hold. Neither has a default: each is off when
// absent, and the block needs at least one.
type ContextWindow struct {
	// ResetAt is the share of the conversation's context window at or above
	// which a reset would be due, for example 0.8.
	ResetAt *float64 `yaml:"reset_at,omitempty"`
	// ProposeHandoffAtTokens is the context size, in tokens, at or above
	// which status proposes handing the conversation off, for example
	// 350000.
	ProposeHandoffAtTokens *Tokens `yaml:"propose_handoff_at_tokens,omitempty"`
}

// Tokens is a whole number of tokens. YAML would otherwise read 350000.5
// as 350000 without saying so; anything but an integer is refused.
type Tokens int64

func (t *Tokens) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.Tag != "!!int" {
		return fmt.Errorf("line %d: %q is not a whole number of tokens", n.Line, n.Value)
	}
	var v int64
	if err := n.Decode(&v); err != nil {
		return err
	}
	*t = Tokens(v)
	return nil
}

// Bounds of loop.context_window.reset_at. Below half a reset gives up a
// conversation with room left in it; above 95% the provider's own
// compaction or limit is likely to act first.
const (
	ContextWindowResetAtMin = 0.5
	ContextWindowResetAtMax = 0.95
)

// Bounds of loop.context_window.propose_handoff_at_tokens. Below 20,000 a
// conversation has hardly started; the top is the largest window the BB
// adapter accepts in a reading.
const (
	ContextWindowProposeAtMin = 20_000
	ContextWindowProposeAtMax = 100_000_000
)

// ContextWindowProposeAt is the loop's handoff proposal threshold in
// tokens, nil when it is not set.
func (l Loop) ContextWindowProposeAt() *int64 {
	if l.ContextWindow == nil || l.ContextWindow.ProposeHandoffAtTokens == nil {
		return nil
	}
	v := int64(*l.ContextWindow.ProposeHandoffAtTokens)
	return &v
}

// ContextWindowResetAt is the loop's threshold, nil when it is not set.
func (l Loop) ContextWindowResetAt() *float64 {
	if l.ContextWindow == nil {
		return nil
	}
	return l.ContextWindow.ResetAt
}

// contextWindowErrors checks loop.context_window. Only a loop whose agent
// reports a context window reading may set it: BB, today.
func (l Loop) contextWindowErrors() []error {
	cw := l.ContextWindow
	if cw == nil {
		return nil
	}
	var errs []error
	if cw.ResetAt == nil && cw.ProposeHandoffAtTokens == nil {
		errs = append(errs, fmt.Errorf("loop.context_window needs reset_at or propose_handoff_at_tokens; neither has a default"))
	}
	if v := cw.ResetAt; v != nil && (math.IsNaN(*v) || *v < ContextWindowResetAtMin || *v > ContextWindowResetAtMax) {
		errs = append(errs, fmt.Errorf("loop.context_window.reset_at must be between %.2f and %.2f, a share of the context window", ContextWindowResetAtMin, ContextWindowResetAtMax))
	}
	if v := cw.ProposeHandoffAtTokens; v != nil && (*v < ContextWindowProposeAtMin || *v > ContextWindowProposeAtMax) {
		errs = append(errs, fmt.Errorf("loop.context_window.propose_handoff_at_tokens must be a whole number of tokens from %d to %d", ContextWindowProposeAtMin, ContextWindowProposeAtMax))
	}
	if l.Adapter != "bb" {
		errs = append(errs, fmt.Errorf("loop.context_window needs a loop on a BB thread (rule: context_window_reading): only BB reports a context window reading, and a %s loop reports none", l.Adapter))
	}
	return errs
}
