package runner

import (
	"encoding/json"

	"github.com/looptender/looptender/internal/config"
)

const acpOfferedValueLimit = 512

type GenericACPSettings struct {
	Model  string
	Effort string
}

func (s GenericACPSettings) check() bool {
	return (s.Model == "" || config.ValidACPOption(s.Model)) && (s.Effort == "" || config.ValidACPOption(s.Effort))
}

type acpGenericOption struct {
	id, category, current string
	offered               map[string]bool
}

type acpGenericWant struct {
	category, value, id string
}

func acpOfferedValues(raw json.RawMessage, into map[string]bool, nested bool) bool {
	var entries []json.RawMessage
	if json.Unmarshal(raw, &entries) != nil {
		return false
	}
	for _, rawEntry := range entries {
		entry, err := cursorObject(rawEntry)
		if err != nil {
			return false
		}
		if group, grouped := entry["options"]; grouped {
			if nested || !acpOfferedValues(group, into, true) {
				return false
			}
			continue
		}
		var value string
		if !acpString(entry, "value", &value) {
			return false
		}
		if config.ValidACPOption(value) {
			into[value] = true
		}
		if len(into) > acpOfferedValueLimit {
			return false
		}
	}
	return true
}

func acpGenericOptions(payload map[string]json.RawMessage) ([]acpGenericOption, bool) {
	raw, ok := payload["configOptions"]
	if !ok {
		return nil, true
	}
	var options []json.RawMessage
	if json.Unmarshal(raw, &options) != nil || len(options) > antigravityACPConfigLimit {
		return nil, false
	}
	seen := map[string]bool{}
	out := make([]acpGenericOption, 0, len(options))
	for _, rawOption := range options {
		fields, err := cursorObject(rawOption)
		o := acpGenericOption{offered: map[string]bool{}}
		if err != nil || !acpString(fields, "id", &o.id) || !acpIdentifier(o.id) || seen[o.id] {
			return nil, false
		}
		seen[o.id] = true
		if _, has := fields["category"]; has && string(fields["category"]) != "null" && (!acpString(fields, "category", &o.category) || !acpIdentifier(o.category)) {
			return nil, false
		}
		var current string
		if acpString(fields, "currentValue", &current) && config.ValidACPOption(current) {
			o.current = current
		}
		if rawOffered, has := fields["options"]; has && !acpOfferedValues(rawOffered, o.offered, false) {
			return nil, false
		}
		out = append(out, o)
	}
	return out, true
}

func acpFindOption(options []acpGenericOption, category string) (acpGenericOption, bool) {
	for _, o := range options {
		if o.category == category {
			return o, true
		}
	}
	for _, o := range options {
		if o.id == category && o.category == "" {
			return o, true
		}
	}
	return acpGenericOption{}, false
}

func acpOptionByID(options []acpGenericOption, id string) (acpGenericOption, bool) {
	for _, o := range options {
		if o.id == id {
			return o, true
		}
	}
	return acpGenericOption{}, false
}

func (g *AntigravityACPGate) unavailable() error {
	err := g.fail()
	g.out.OptionUnavailable = true
	return err
}

func (g *AntigravityACPGate) resolveGenericOptions(payload map[string]json.RawMessage) error {
	options, ok := acpGenericOptions(payload)
	if !ok {
		return g.fail()
	}
	for i, want := range g.genericWants {
		o, found := acpFindOption(options, want.category)
		if !found || !o.offered[want.value] {
			return g.unavailable()
		}
		g.genericWants[i].id = o.id
		if o.current != want.value {
			g.pending = append(g.pending, [2]string{o.id, want.value})
		}
	}
	if len(g.pending) > 0 {
		g.phase = "configuring"
		return nil
	}
	g.phase = "ready"
	return nil
}

func (g *AntigravityACPGate) settleGenericOption(payload map[string]json.RawMessage) error {
	options, ok := acpGenericOptions(payload)
	if !ok || len(g.pending) == 0 {
		return g.fail()
	}
	if o, found := acpOptionByID(options, g.pending[0][0]); !found || o.current != g.pending[0][1] {
		return g.unavailable()
	}
	g.pending = g.pending[1:]
	if len(g.pending) > 0 {
		g.phase = "configuring"
		return nil
	}
	for _, want := range g.genericWants {
		if o, found := acpOptionByID(options, want.id); !found || o.current != want.value {
			return g.unavailable()
		}
	}
	g.phase = "ready"
	return nil
}

func (g *AntigravityACPGate) genericModelUpdate(update map[string]json.RawMessage) error {
	if len(g.genericWants) == 0 || (g.phase != "ready" && g.phase != "prompting" && g.phase != "cancelling") {
		return nil
	}
	options, ok := acpGenericOptions(update)
	if !ok {
		return g.fail()
	}
	for _, want := range g.genericWants {
		if want.category != "model" {
			continue
		}
		if o, found := acpOptionByID(options, want.id); found && o.current != want.value {
			return g.unavailable()
		}
	}
	return nil
}
