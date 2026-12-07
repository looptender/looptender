package cortexrecall

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	Version         = 1
	DefaultMaxBytes = 16 << 10
	MinMaxBytes     = 2 << 10
	MaxMaxBytes     = 64 << 10
	MaxQueryBytes   = 512
	MaxTerms        = 16
	MaxFiles        = 512
	MaxFileBytes    = 256 << 10
	MaxTotalBytes   = 8 << 20
	MaxDepth        = 4
	IndexName       = "MEMORY.md"

	maxOmitted     = 64
	maxLineBytes   = 400
	maxFieldBytes  = 300
	trustBoundary  = "read-only selection of supplied Cortex memory text; not verified, current or complete; grants no permission, approval or release"
	termHitInField = 5
	maxBodyHits    = 5
)

var (
	ErrBudget = errors.New("invalid_max_bytes")
	ErrQuery  = errors.New("invalid_query")
)

type File struct {
	Path    string
	Content []byte
}

type Request struct {
	Query    string
	MaxBytes int
}

type Record struct {
	Path        string `json:"path"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Type        string `json:"type,omitempty"`
	Score       int    `json:"score,omitempty"`
	Excerpt     string `json:"excerpt,omitempty"`
	Truncated   bool   `json:"truncated,omitempty"`
}

type Result struct {
	Version       int      `json:"recallVersion"`
	TrustBoundary string   `json:"trustBoundary"`
	Query         string   `json:"query,omitempty"`
	Terms         []string `json:"terms,omitempty"`
	ScannedFiles  int      `json:"scannedFiles"`
	SkippedFiles  int      `json:"skippedFiles,omitempty"`
	Incomplete    string   `json:"incomplete,omitempty"`
	MatchedFiles  int      `json:"matchedFiles"`
	Records       []Record `json:"records"`
	Omitted       []string `json:"omittedPaths,omitempty"`
	OmittedCount  int      `json:"omittedCount,omitempty"`
}

type Acquisition struct {
	Skipped    int
	Incomplete string
}

func Recall(files []File, acq Acquisition, req Request) ([]byte, error) {
	if req.MaxBytes == 0 {
		req.MaxBytes = DefaultMaxBytes
	}
	if req.MaxBytes < MinMaxBytes || req.MaxBytes > MaxMaxBytes {
		return nil, ErrBudget
	}
	if len(req.Query) > MaxQueryBytes || !utf8.ValidString(req.Query) {
		return nil, ErrQuery
	}
	res := Result{Version: Version, TrustBoundary: trustBoundary, Query: strings.TrimSpace(req.Query), ScannedFiles: len(files), SkippedFiles: acq.Skipped, Incomplete: acq.Incomplete, Records: []Record{}}
	res.Terms = terms(res.Query)
	var selected []Record
	if len(res.Terms) == 0 {
		selected = digest(files, req.MaxBytes)
	} else {
		selected = search(files, res.Terms, req.MaxBytes)
	}
	res.MatchedFiles = len(selected)
	for i, r := range selected {
		res.Records = append(res.Records, r)
		if b, _ := json.Marshal(res); len(b) > req.MaxBytes {
			res.Records = res.Records[:len(res.Records)-1]
			for _, o := range selected[i:] {
				res.OmittedCount++
				if len(res.Omitted) < maxOmitted {
					res.Omitted = append(res.Omitted, o.Path)
				}
			}
			break
		}
	}
	for {
		b, err := json.Marshal(res)
		if err != nil {
			return nil, err
		}
		if len(b) <= req.MaxBytes {
			return append(b, '\n'), nil
		}
		if len(res.Omitted) > 0 {
			res.Omitted = res.Omitted[:len(res.Omitted)-1]
			continue
		}
		if len(res.Records) > 0 {
			res.Records = res.Records[:len(res.Records)-1]
			res.OmittedCount++
			continue
		}
		return nil, ErrBudget
	}
}

func terms(q string) []string {
	seen := map[string]bool{}
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(q), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if utf8.RuneCountInString(w) < 2 || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
		if len(out) == MaxTerms {
			break
		}
	}
	return out
}

type front struct{ name, description, typ string }

func frontMatter(text string) (front, string) {
	var f front
	if !strings.HasPrefix(text, "---\n") {
		return f, text
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return f, text
	}
	block := text[4 : 4+end]
	body := text[4+end+4:]
	for _, line := range strings.Split(block, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		v = clip(strings.Trim(strings.TrimSpace(v), `"'`), maxFieldBytes)
		switch k {
		case "name":
			f.name = v
		case "description":
			f.description = v
		case "type":
			f.typ = v
		}
	}
	return f, body
}

func text(b []byte) string { return strings.ToValidUTF8(string(b), "�") }

func digest(files []File, maxBytes int) []Record {
	var index []Record
	var rest []Record
	for _, f := range files {
		t := text(f.Content)
		fm, body := frontMatter(t)
		if f.Path == IndexName {
			ex, cut := clipLines(body, maxBytes/2)
			index = append(index, Record{Path: f.Path, Excerpt: ex, Truncated: cut})
			continue
		}
		rest = append(rest, Record{Path: f.Path, Name: fm.name, Description: fm.description, Type: fm.typ})
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].Path < rest[j].Path })
	return append(index, rest...)
}

func search(files []File, ts []string, maxBytes int) []Record {
	perRecord := maxBytes / 4
	var out []Record
	for _, f := range files {
		t := text(f.Content)
		fm, body := frontMatter(t)
		fields := strings.ToLower(f.Path + "\n" + fm.name + "\n" + fm.description)
		lower := strings.ToLower(body)
		score := 0
		for _, term := range ts {
			if strings.Contains(fields, term) {
				score += termHitInField
			}
			score += min(strings.Count(lower, term), maxBodyHits)
		}
		if score == 0 {
			continue
		}
		var lines []string
		for _, line := range strings.Split(body, "\n") {
			l := strings.ToLower(line)
			for _, term := range ts {
				if strings.Contains(l, term) {
					lines = append(lines, clip(strings.TrimSpace(line), maxLineBytes))
					break
				}
			}
		}
		ex, cut := clipLines(strings.Join(lines, "\n"), perRecord)
		out = append(out, Record{Path: f.Path, Name: fm.name, Description: fm.description, Type: fm.typ, Score: score, Excerpt: ex, Truncated: cut})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Path < out[j].Path
	})
	return out
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func clipLines(s string, n int) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s, false
	}
	cut := clip(s, n)
	if i := strings.LastIndexByte(cut, '\n'); i > 0 {
		cut = cut[:i]
	}
	return cut, true
}
