package cortexrecords

import (
	"fmt"
	"strings"
	"time"
)

const (
	MaxFireOnEntries    = 16
	MaxFireOnEntryBytes = 256
)

type FireOn struct {
	Wake      bool       `json:"wake,omitempty"`
	Paths     []string   `json:"paths,omitempty"`
	Commands  []string   `json:"commands,omitempty"`
	NotBefore *time.Time `json:"notBefore,omitempty"`
}

var allowedFireOnKeys = map[string]struct{}{"wake": {}, "paths": {}, "commands": {}, "notBefore": {}}

func decodeFireOn(v any, relPath string, blockIndex int) (*FireOn, error) {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, refuse(RefusalInvalidField, "fireOn must be a JSON object",
			fmt.Sprintf("%s block %d fireOn is not an object", relPath, blockIndex))
	}
	if err := checkExactKeys(obj, allowedFireOnKeys, "fireOn", relPath, blockIndex); err != nil {
		return nil, err
	}
	f := &FireOn{}
	if w, has := obj["wake"]; has {
		b, ok := w.(bool)
		if !ok {
			return nil, refuse(RefusalInvalidField, "fireOn.wake must be a boolean",
				fmt.Sprintf("%s block %d fireOn.wake is not a boolean", relPath, blockIndex))
		}
		f.Wake = b
	}
	var err error
	if f.Paths, err = optionalStringSliceField(obj, "paths", relPath, blockIndex); err != nil {
		return nil, err
	}
	if f.Commands, err = optionalStringSliceField(obj, "commands", relPath, blockIndex); err != nil {
		return nil, err
	}
	if f.NotBefore, err = decodeNotBefore(obj, relPath, blockIndex); err != nil {
		return nil, err
	}
	return f, nil
}

func decodeNotBefore(obj map[string]any, relPath string, blockIndex int) (*time.Time, error) {
	v, has := obj["notBefore"]
	if !has {
		return nil, nil
	}
	s, ok := v.(string)
	if !ok {
		return nil, refuse(RefusalInvalidField, "fireOn.notBefore must be an RFC 3339 timestamp",
			fmt.Sprintf("%s block %d fireOn.notBefore is not a string", relPath, blockIndex))
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil, refuse(RefusalInvalidField, "fireOn.notBefore must be an RFC 3339 timestamp",
			fmt.Sprintf("%s block %d fireOn.notBefore is not an RFC 3339 timestamp", relPath, blockIndex))
	}
	t = t.UTC()
	return &t, nil
}

func (f FireOn) heldUntilLater(now time.Time) bool {
	return f.NotBefore != nil && (now.IsZero() || now.Before(*f.NotBefore))
}

func validFireOn(f FireOn, kind RecordKind) bool {
	if kind != KindLaneObligation && kind != KindPersonDecision {
		return false
	}
	if !f.Wake && len(f.Paths) == 0 && len(f.Commands) == 0 {
		return false
	}
	for _, list := range []struct {
		entries []string
		valid   func(string) bool
	}{{f.Paths, validPathPattern}, {f.Commands, validCommandPrefix}} {
		if list.entries == nil {
			continue
		}
		if len(list.entries) == 0 || len(list.entries) > MaxFireOnEntries {
			return false
		}
		seen := map[string]bool{}
		for _, e := range list.entries {
			if seen[e] || !list.valid(e) {
				return false
			}
			seen[e] = true
		}
	}
	return true
}

func validPathPattern(p string) bool {
	if !validText(p, MaxFireOnEntryBytes, false) || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || strings.TrimSpace(p) != p {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
		if strings.Contains(seg, "**") && seg != "**" {
			return false
		}
	}
	return true
}

func validCommandPrefix(c string) bool {
	return validText(c, MaxFireOnEntryBytes, false) && strings.Join(strings.Fields(c), " ") == c
}

func matchPath(pattern, p string) bool {
	return matchSegments(strings.Split(pattern, "/"), strings.Split(p, "/"))
}

func matchSegments(pat, segs []string) bool {
	next := make([]bool, len(segs)+1)
	next[len(segs)] = true
	for i := len(pat) - 1; i >= 0; i-- {
		cur := make([]bool, len(segs)+1)
		for j := len(segs); j >= 0; j-- {
			if pat[i] == "**" {
				cur[j] = next[j] || (j < len(segs) && cur[j+1])
			} else {
				cur[j] = j < len(segs) && matchSegment(pat[i], segs[j]) && next[j+1]
			}
		}
		next = cur
	}
	return next[0]
}

func matchSegment(pat, s string) bool {
	parts := strings.Split(pat, "*")
	if len(parts) == 1 {
		return pat == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	last := parts[len(parts)-1]
	for _, mid := range parts[1 : len(parts)-1] {
		i := strings.Index(s, mid)
		if i < 0 {
			return false
		}
		s = s[i+len(mid):]
	}
	return len(s) >= len(last) && strings.HasSuffix(s, last)
}

func matchCommand(prefix string, tokens []string) bool {
	want := strings.Fields(prefix)
	if len(tokens) < len(want) {
		return false
	}
	for i, w := range want {
		if tokens[i] != w {
			return false
		}
	}
	return true
}

type WarningCode string

const WarnObligationWithoutCue WarningCode = "open_obligation_without_cue"

type Warning struct {
	Code     WarningCode `json:"code"`
	RecordID string      `json:"recordId"`
}

func obligationWarnings(records []EvaluatedRecord) []Warning {
	var out []Warning
	for _, rec := range records {
		if rec.Kind == KindLaneObligation && rec.Status == StatusActive && len(rec.AssertedSupersededBy) == 0 &&
			rec.FireOn == nil && rec.AppliesTo == nil {
			out = append(out, Warning{WarnObligationWithoutCue, rec.ID})
		}
	}
	return out
}
