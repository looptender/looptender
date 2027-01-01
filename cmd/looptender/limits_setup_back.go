package main

import (
	"errors"
	"fmt"
	"slices"

	"gopkg.in/yaml.v3"

	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
)

const (
	limitsBackAutomatic = "automatic"
	limitsBackPerson    = "person"

	limitsBackStays = "Stays where it moved until a person moves it back."
)

var limitsBackSaid = map[string]string{limitsBackAutomatic: "by itself", limitsBackPerson: "only by a person"}

type limitsGoBack struct {
	Before string `json:"before,omitempty"`
	After  string `json:"after"`
	Text   string `json:"text"`
}

type limitsGoBackNow struct {
	By     string `json:"by"`
	Chosen bool   `json:"chosen"`
	Can    bool   `json:"can"`
	Text   string `json:"text,omitempty"`
}

func (r limitsSetupRequest) onlyGoBack() bool {
	return r.GoBack != "" && len(r.Steps) == 0 && r.Change == nil && !r.UseDefault
}

func checkLimitsGoBack(r limitsSetupRequest) error {
	if !slices.Contains([]string{"", limitsBackAutomatic, limitsBackPerson}, r.GoBack) {
		return errors.New("Who takes a coordinator back is not known. Choose by itself (automatic) or only by a person (person).")
	}
	if r.GoBack != "" && len(r.Loops) == 0 {
		return errors.New("Going back is set for each coordinator, not on the default list. Choose at least one coordinator.")
	}
	return nil
}

func limitsBackBy(l config.Loop) string {
	if l.SwitchBack.Enabled {
		return limitsBackAutomatic
	}
	return limitsBackPerson
}

func limitsBackChosen(l config.Loop, raw []byte) bool {
	if l.SwitchBack.Enabled {
		return true
	}
	var doc yaml.Node
	if yaml.Unmarshal(raw, &doc) != nil {
		return false
	}
	return yamlMapValue(yamlMapValue(yamlMapValue(yamlRoot(&doc), "loop"), "switch_back"), "enabled") != nil
}

func limitsBackStop(l config.Loop) (string, string) {
	switch kind := l.Probe.Kind; {
	case l.PrimaryCandidate().BillingBasis() == billing.Metered:
		return "It cannot go back by itself, because its first model is paid by use and Looptender never checks such a model by itself.", "Move it back in Studio, or start it on a subscription."
	case kind == "":
		return "It cannot go back by itself, because which provider it starts on is not recorded, so that model cannot be checked.", "Add loop.provider to its configuration."
	case kind == "command" && len(l.Probe.Command) == 0 || slices.Contains([]string{"bb", "claude", "codex"}, l.Adapter) && !slices.Contains([]string{"claude", "codex", "command"}, kind):
		return "It cannot go back by itself, because its first model cannot be checked the way loop.probe says.", "Correct loop.probe in its configuration, or take it out."
	}
	return "", ""
}

func limitsBackNow(l config.Loop, raw []byte) *limitsGoBackNow {
	out := &limitsGoBackNow{By: limitsBackBy(l), Chosen: limitsBackChosen(l, raw)}
	why, fix := limitsBackStop(l)
	if out.Can = why == ""; !out.Can {
		out.Text = why + " " + fix
	}
	return out
}

func (c *limitsLoopChange) planGoBack(asked string) error {
	l := c.cfg.Loop
	by, chosen := limitsBackBy(l), limitsBackChosen(l, c.raw)
	why, fix := limitsBackStop(l)
	had := len(c.candidates()) > 0
	next := by
	switch {
	case asked == limitsBackAutomatic && why != "":
		return errors.New(why + " " + fix)
	case asked != "":
		next = asked
	case !chosen && !had && !c.follows && why == "":
		next = limitsBackAutomatic
	}
	c.GoBack = &limitsGoBack{After: next, Text: limitsBackStays}
	if had {
		c.GoBack.Before = by
	}
	switch {
	case next == limitsBackAutomatic:
		c.GoBack.Text = fmt.Sprintf("Goes back to %s by itself once its limit has reset.", limitsModelWords(l.PrimaryCandidate().Agent))
	case why != "":
		c.GoBack.Text += " " + why + " " + fix
	case asked == "" && !chosen:
		c.GoBack.Text += " Nobody has chosen that yet."
	}
	if next != by || asked != "" && !chosen {
		c.setBack = next
	}
	return nil
}

func (s *limitsSetup) goBackOnly(c *limitsLoopChange) error {
	c.After, c.Change = c.Before, limitsSame
	if len(c.candidates()) == 0 {
		return errors.New("It has no fallbacks, so it never moves and has nothing to go back from. Set its steps first.")
	}
	return s.seal(c, c.raw, nil, c.raw)
}

func limitsSetGoBack(raw []byte, by string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	loop := yamlMapValue(yamlRoot(&doc), "loop")
	if loop == nil || loop.Kind != yaml.MappingNode {
		return nil, errors.New("not editable")
	}
	value := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: fmt.Sprintf("%t", by == limitsBackAutomatic)}
	switch back := yamlMapValue(loop, "switch_back"); {
	case back == nil || back.Kind == yaml.ScalarNode && back.Tag == "!!null":
		yamlMapSet(loop, "switch_back", &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!str", Value: "enabled"}, value}})
	case back.Kind != yaml.MappingNode:
		return nil, errors.New("not editable")
	default:
		if old := yamlMapValue(back, "enabled"); old != nil {
			value.HeadComment, value.LineComment, value.FootComment = old.HeadComment, old.LineComment, old.FootComment
		}
		yamlMapSet(back, "enabled", value)
	}
	return limitsWriteYAML(&doc, raw)
}
