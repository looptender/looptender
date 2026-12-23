package cortexpack

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	Name    = "default"
	Version = 1
	Source  = "built-in"
	File    = "AGENTS.md"

	markerWord = "looptender-pack:"
	endMarker  = "<!-- " + markerWord + "end " + Name + " -->"
	heading    = "## Working rules"
)

type Entry struct {
	ID        string `json:"id"`
	Rule      string `json:"rule"`
	Suggested bool   `json:"suggested"`
}

func Entries() []Entry {
	return []Entry{
		{ID: "prove-ci-changes", Suggested: true, Rule: "Prove a CI change on real CI with a passing case and a failing control before relying on it."},
		{ID: "no-code-comments", Rule: "Do not add comments to new or changed code. Use clear names and small functions, and put explanations in the docs or the pull request. Directives a tool needs are allowed."},
		{ID: "no-ai-attribution", Rule: "Do not add an AI trailer, footer or credit to commits, pull requests, comments or release notes."},
		{ID: "consumer-copy-without-version-status", Rule: "The README, site and repository description say what the project is, what it is for and its key details. Version-by-version status belongs in the roadmap."},
		{ID: "docs-upkeep", Rule: "Every few merged pull requests, check the roadmap, setup guides and privacy statements against the source, and correct or remove what is out of date in a reviewed pull request."},
	}
}

func Digest() string {
	data, _ := json.Marshal(struct {
		Name    string  `json:"name"`
		Version int     `json:"version"`
		Entries []Entry `json:"entries"`
	}{Name, Version, Entries()})
	return digest(data)
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

var (
	ErrEdited       = errors.New("section_edited")
	ErrOtherVersion = errors.New("section_other_version")
	ErrUnknownEntry = errors.New("unknown_entry")
	ErrNotText      = errors.New("file_not_text")
)

type Change struct {
	Before  []byte
	After   []byte
	Added   []string
	Already []string
	Diff    []string
}

func section(ids []string) []string {
	body := []string{heading, ""}
	for _, e := range Entries() {
		if slices.Contains(ids, e.ID) {
			body = append(body, "- "+e.Rule)
		}
	}
	body = append(body, "")
	begin := fmt.Sprintf("<!-- %sbegin %s@%d %s -->", markerWord, Name, Version, digest([]byte(strings.Join(body, "\n"))))
	return append(append([]string{begin}, body...), endMarker)
}

type found struct {
	ids        []string
	lines      []string
	start, end int
}

func find(data []byte) (*found, error) {
	var marks, starts []int
	var lines []string
	offset := 0
	for _, raw := range bytes.SplitAfter(data, []byte("\n")) {
		line := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
		if strings.Contains(line, markerWord) {
			marks = append(marks, len(lines))
		}
		lines, starts = append(lines, line), append(starts, offset)
		offset += len(raw)
	}
	if len(marks) == 0 {
		return nil, nil
	}
	if len(marks) != 2 {
		return nil, ErrEdited
	}
	got := lines[marks[0] : marks[1]+1]
	if owner, ok := strings.CutPrefix(got[0], "<!-- "+markerWord+"begin "); ok && !strings.HasPrefix(owner, fmt.Sprintf("%s@%d ", Name, Version)) {
		return nil, ErrOtherVersion
	}
	var ids []string
	for _, e := range Entries() {
		if slices.Contains(got, "- "+e.Rule) {
			ids = append(ids, e.ID)
		}
	}
	if len(ids) == 0 || !slices.Equal(got, section(ids)) {
		return nil, ErrEdited
	}
	return &found{ids: ids, lines: got, start: starts[marks[0]], end: starts[marks[1]] + len(endMarker)}, nil
}

func Plan(before []byte, take []string) (Change, error) {
	c := Change{Before: before, After: before}
	for _, id := range take {
		if !slices.ContainsFunc(Entries(), func(e Entry) bool { return e.ID == id }) {
			return c, fmt.Errorf("%w: %s", ErrUnknownEntry, id)
		}
	}
	if !utf8.Valid(before) || bytes.IndexByte(before, 0) >= 0 {
		return c, ErrNotText
	}
	old, err := find(before)
	if err != nil {
		return c, err
	}
	var ids []string
	for _, e := range Entries() {
		switch {
		case old != nil && slices.Contains(old.ids, e.ID):
			c.Already = append(c.Already, e.ID)
		case slices.Contains(take, e.ID):
			c.Added = append(c.Added, e.ID)
		default:
			continue
		}
		ids = append(ids, e.ID)
	}
	if len(c.Added) == 0 {
		return c, nil
	}
	eol := "\n"
	if bytes.Contains(before, []byte("\r\n")) {
		eol = "\r\n"
	}
	lines := section(ids)
	text := strings.Join(lines, eol)
	if old != nil {
		c.After = slices.Concat(before[:old.start], []byte(text), before[old.end:])
		c.Diff = diff(old.lines, lines)
		return c, nil
	}
	gap := ""
	if len(before) > 0 {
		if !bytes.HasSuffix(before, []byte("\n")) {
			gap = eol
		}
		if !bytes.HasSuffix(before, []byte("\n"+eol)) {
			gap += eol
		}
	}
	c.After = slices.Concat(before, []byte(gap+text+eol))
	c.Diff = diff(nil, lines)
	return c, nil
}

func diff(old, new []string) []string {
	var out []string
	for _, l := range old {
		if !slices.Contains(new, l) {
			out = append(out, "-"+l)
		}
	}
	for _, l := range new {
		if slices.Contains(old, l) {
			out = append(out, " "+l)
		} else {
			out = append(out, "+"+l)
		}
	}
	return out
}
