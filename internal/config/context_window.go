package config

import (
	"fmt"
	"math"

	"gopkg.in/yaml.v3"
)

type ContextWindow struct {
	ResetAt                *float64 `yaml:"reset_at,omitempty"`
	ProposeHandoffAtTokens *Tokens  `yaml:"propose_handoff_at_tokens,omitempty"`
}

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

const (
	ContextWindowResetAtMin = 0.5
	ContextWindowResetAtMax = 0.95
)

const (
	ContextWindowProposeAtMin = 20_000
	ContextWindowProposeAtMax = 100_000_000
)

func (l Loop) ContextWindowProposeAt() *int64 {
	if l.ContextWindow == nil || l.ContextWindow.ProposeHandoffAtTokens == nil {
		return nil
	}
	v := int64(*l.ContextWindow.ProposeHandoffAtTokens)
	return &v
}

func (l Loop) ContextWindowResetAt() *float64 {
	if l.ContextWindow == nil {
		return nil
	}
	return l.ContextWindow.ResetAt
}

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
