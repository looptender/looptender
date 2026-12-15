package cortexjournal

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	Version = 1
	Dir     = ".journal"
	Name    = "writes.jsonl"
	Path    = Dir + "/" + Name

	ByPerson       = "person"
	ByLoop         = "loop"
	ByLane         = "lane"
	ByAutomation   = "automation"
	ByUnattributed = "unattributed"

	OpAppend       = "append"
	OpCreate       = "create"
	OpIndexAdd     = "index_line_add"
	OpIndexReplace = "index_line_replace"
	OpDecision     = "decision"

	maxName = 64
)

var awayPattern = regexp.MustCompile(`^aw-[0-9a-f]{4,16}$`)

var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._ -]*$`)

type By struct {
	Kind   string `json:"kind"`
	Loop   string `json:"loop,omitempty"`
	Lane   string `json:"lane,omitempty"`
	Device string `json:"device,omitempty"`
	Person string `json:"person,omitempty"`
}

type Entry struct {
	Version int       `json:"version"`
	Seq     int64     `json:"seq"`
	Op      string    `json:"op"`
	File    string    `json:"file"`
	Before  string    `json:"before,omitempty"`
	After   string    `json:"after"`
	Size    int64     `json:"size"`
	Time    time.Time `json:"time"`
	By      By        `json:"by"`
	Away    string    `json:"away,omitempty"`
}

type Observed struct {
	Missing bool
	Size    int64
	Digest  string
}

type Drift struct {
	File      string    `json:"file"`
	State     string    `json:"state"`
	LastSeq   int64     `json:"lastSeq"`
	Journaled time.Time `json:"journaled"`
	LastBy    By        `json:"lastBy"`
}

const (
	DriftChanged = "changed"
	DriftMissing = "missing"
)

func Digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func validName(s string) bool {
	return s != "" && len(s) <= maxName && namePattern.MatchString(s) && strings.TrimSpace(s) == s
}

func (b By) Validate() error {
	opt := func(s string) bool { return s == "" || validName(s) }
	if !opt(b.Loop) || !opt(b.Lane) || !opt(b.Device) || !opt(b.Person) {
		return errors.New("by_name_invalid")
	}
	switch b.Kind {
	case ByPerson:
		if b.Lane != "" {
			return errors.New("by_invalid")
		}
	case ByLoop:
		if b.Loop == "" || b.Lane != "" || b.Person != "" {
			return errors.New("by_invalid")
		}
	case ByLane:
		if b.Lane == "" || b.Person != "" {
			return errors.New("by_invalid")
		}
	case ByAutomation:
		if b.Loop == "" || b.Lane != "" || b.Person != "" {
			return errors.New("by_invalid")
		}
	default:
		return errors.New("by_invalid")
	}
	return nil
}

func (b By) Label() string {
	switch b.Kind {
	case ByPerson:
		if b.Loop != "" {
			return "person · loop " + b.Loop
		}
		return "person"
	case ByLoop:
		return "loop " + b.Loop
	case ByLane:
		if b.Loop != "" {
			return "lane " + b.Lane + " · loop " + b.Loop
		}
		return "lane " + b.Lane
	case ByAutomation:
		return "automation " + b.Loop
	}
	return b.Kind
}

func Stamp(t time.Time, b By) string {
	return t.UTC().Format("2006-01-02 15:04 UTC") + " · " + b.Label()
}

func Parse(data []byte) ([]Entry, int) {
	var out []Entry
	bad := 0
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var e Entry
		if json.Unmarshal(line, &e) != nil || e.Version != Version || e.Seq <= 0 || e.File == "" || e.After == "" {
			bad++
			continue
		}
		if !validAway(e) {
			e.Away = ""
		}
		out = append(out, e)
	}
	return out, bad
}

func validAway(e Entry) bool {
	return e.Away == "" || (e.Op == OpDecision && awayPattern.MatchString(e.Away))
}

func LastSeq(entries []Entry) int64 {
	var n int64
	for _, e := range entries {
		if e.Seq > n {
			n = e.Seq
		}
	}
	return n
}

func Append(journal []byte, add ...Entry) ([]byte, []Entry, error) {
	entries, _ := Parse(journal)
	seq := LastSeq(entries)
	out := append([]byte{}, journal...)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	done := make([]Entry, 0, len(add))
	for _, e := range add {
		if err := e.By.Validate(); err != nil {
			return nil, nil, err
		}
		if !validAway(e) {
			return nil, nil, errors.New("away_invalid")
		}
		seq++
		e.Version, e.Seq = Version, seq
		e.Time = e.Time.UTC().Truncate(time.Second)
		line, err := json.Marshal(e)
		if err != nil {
			return nil, nil, err
		}
		out = append(append(out, line...), '\n')
		done = append(done, e)
	}
	return out, done, nil
}

func Latest(entries []Entry) map[string]Entry {
	out := map[string]Entry{}
	for _, e := range entries {
		if cur, ok := out[e.File]; !ok || e.Seq > cur.Seq {
			out[e.File] = e
		}
	}
	return out
}

func Unattributed(entries []Entry, observe func(file string) Observed) []Drift {
	latest := Latest(entries)
	files := make([]string, 0, len(latest))
	for f := range latest {
		files = append(files, f)
	}
	sort.Strings(files)
	var out []Drift
	for _, f := range files {
		e := latest[f]
		o := observe(f)
		d := Drift{File: f, LastSeq: e.Seq, Journaled: e.Time, LastBy: e.By}
		switch {
		case o.Missing:
			d.State = DriftMissing
		case o.Size != e.Size || o.Digest != e.After:
			d.State = DriftChanged
		default:
			continue
		}
		out = append(out, d)
	}
	return out
}

func Compact(entries []Entry) []byte {
	latest := Latest(entries)
	keep := make([]Entry, 0, len(latest))
	for _, e := range latest {
		keep = append(keep, e)
	}
	sort.Slice(keep, func(i, j int) bool { return keep[i].Seq < keep[j].Seq })
	var out []byte
	for _, e := range keep {
		line, err := json.Marshal(e)
		if err != nil {
			continue
		}
		out = append(append(out, line...), '\n')
	}
	return out
}
