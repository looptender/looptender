package cortexrecords

import (
	"fmt"
	"strings"
)

// A fireOn cue is a supplied claim saying when an open obligation should be
// put in front of an agent: at a wake, before a matching path is read or
// changed, or before a matching shell command runs. It is an optional key on
// version 1 and version 2 records, like appliesTo, and is accepted only on
// lane_obligation and person_decision records. It never grants authority and
// is never read by supervision.

const (
	// MaxFireOnEntries bounds paths and commands separately.
	MaxFireOnEntries = 16
	// MaxFireOnEntryBytes bounds one path pattern or command prefix.
	MaxFireOnEntryBytes = 256
)

// FireOn is the decoded cue. Wake fires at a supervised wake; Paths are
// repository-relative patterns ("*" within a segment, "**" across
// segments); Commands are whole-token command prefixes.
type FireOn struct {
	Wake     bool     `json:"wake,omitempty"`
	Paths    []string `json:"paths,omitempty"`
	Commands []string `json:"commands,omitempty"`
}

var allowedFireOnKeys = map[string]struct{}{"wake": {}, "paths": {}, "commands": {}}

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
	return f, nil
}

// validFireOn refuses a cue on any kind other than lane_obligation and
// person_decision, a cue with no entry at all (wake absent or false and no
// paths or commands), an empty or oversized list, a duplicate entry, and an
// entry that is not a valid path pattern or command prefix.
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

// validPathPattern accepts a repository-relative slash path whose segments
// are non-empty, not "." or "..", and use "**" only as a whole segment.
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

// validCommandPrefix accepts one line of whitespace-separated tokens with
// single spaces between them.
func validCommandPrefix(c string) bool {
	return validText(c, MaxFireOnEntryBytes, false) && strings.Join(strings.Fields(c), " ") == c
}

// matchPath reports whether a validated pattern matches a clean
// repository-relative slash path.
func matchPath(pattern, p string) bool {
	return matchSegments(strings.Split(pattern, "/"), strings.Split(p, "/"))
}

func matchSegments(pat, segs []string) bool {
	if len(pat) == 0 {
		return len(segs) == 0
	}
	if pat[0] == "**" {
		for i := 0; i <= len(segs); i++ {
			if matchSegments(pat[1:], segs[i:]) {
				return true
			}
		}
		return false
	}
	return len(segs) > 0 && matchSegment(pat[0], segs[0]) && matchSegments(pat[1:], segs[1:])
}

// matchSegment matches one segment where "*" stands for any run of
// characters, including none. Every other character is literal.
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

// matchCommand reports whether the command's leading tokens equal the
// prefix's tokens: "git tag" matches "git tag v1.2.0", not "git tagx".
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

// WarningCode is a fixed, privacy-safe code for a record set that is valid
// but has a record that will likely not do what its writer meant. A warning
// never refuses input.
type WarningCode string

// WarnObligationWithoutCue: an active lane obligation with neither fireOn nor
// appliesTo. Nothing puts it in front of an agent; it reaches one only when
// that agent happens to read it.
const WarnObligationWithoutCue WarningCode = "open_obligation_without_cue"

// Warning names the record a warning is about. RecordID is private supplied
// text: callers MUST NOT emit it unless --private is set.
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
