package ask

import (
	"bytes"
	"encoding/json"
	"io"
)

type Pointer struct {
	Page    string `json:"page"`
	Section string `json:"section,omitempty"`
	Loop    string `json:"loop,omitempty"`
	Target  string `json:"target,omitempty"`
	Title   string `json:"title"`
}

type pointerPage struct {
	name     string
	loop     bool
	sections map[string]string
}

var pointerPages = map[string]pointerPage{
	"overview":  {name: "Overview", sections: map[string]string{"needs_you": "Needs you", "loops": "Loops", "usage": "Usage"}},
	"work":      {name: "Work", loop: true},
	"accounts":  {name: "Accounts", sections: map[string]string{"order": "Route order", "holds": "Holds"}},
	"routes":    {name: "Routes", loop: true, sections: map[string]string{"fallbacks": "Fallbacks", "loops": "Loops", "timing": "Timing"}},
	"memory":    {name: "Memory", sections: map[string]string{"due": "Due", "decisions": "Decisions", "shared_rules": "Shared rules"}},
	"skills":    {name: "Skills"},
	"schedules": {name: "Schedules"},
	"settings":  {name: "Settings", sections: map[string]string{"notices": "Notices", "identifiers": "Identifiers", "start_at_login": "Start at login"}},
}

func PointerPages() []string {
	return []string{"overview", "work", "accounts", "routes", "memory", "skills", "schedules", "settings"}
}

func rawField(text, name string) json.RawMessage {
	var raw map[string]json.RawMessage
	body := jsonObject(text)
	if body == "" || json.Unmarshal([]byte(body), &raw) != nil || isNullJSON(raw[name]) {
		return nil
	}
	return raw[name]
}

func HasRawPointer(text string) bool { return rawField(text, "open") != nil }

func ValidatePointer(raw json.RawMessage, catalog Catalog) *Pointer {
	if isNullJSON(raw) {
		return nil
	}
	trimmed := bytes.TrimSpace(raw)
	if trimmed[0] != '{' {
		return nil
	}
	var in struct {
		Page    string `json:"page"`
		Section string `json:"section"`
		Loop    string `json:"loop"`
	}
	d := json.NewDecoder(bytes.NewReader(trimmed))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF {
		return nil
	}
	page, ok := pointerPages[in.Page]
	if !ok {
		return nil
	}
	out := &Pointer{Page: in.Page, Title: "Open " + page.name}
	if in.Section != "" {
		label, ok := page.sections[in.Section]
		if !ok {
			return nil
		}
		out.Section = in.Section
		out.Title += " · " + label
	}
	if in.Loop != "" {
		if !page.loop || !proposalTokenPattern.MatchString(in.Loop) {
			return nil
		}
		loop, ok := catalog.Loops[in.Loop]
		if !ok || loop.Archived || !catalog.namesLoop(loop.Key) {
			return nil
		}
		out.Loop = loop.Key
		out.Target = loop.Name
		if out.Target == "" {
			out.Target = loop.Key
		}
		out.Title += " · " + out.Target
	}
	return out
}
