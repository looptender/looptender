package cortexskills

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const (
	MaxRoots       = 64
	MaxEntries     = 2048
	MaxFiles       = 256
	MaxDepth       = 4
	MaxFileBytes   = 64 << 10
	MaxTotalBytes  = 8 << 20
	MaxFrontmatter = 16 << 10
	MaxPathBytes   = 4096
)

type Observation struct {
	Root                                         int
	Path, DirectoryID, LinkTarget, Code, FileKey string
	Data                                         []byte
	ModTime                                      time.Time
}
type Root struct {
	Path, Scope, Layout, Code, StoppedAt string
	Entries                              int
	Skipped                              []string
}

func NotInstalled(name string) bool {
	return name == ".trash" || name == ".staging"
}

type RootView struct {
	Alias           string   `json:"alias"`
	Scope           string   `json:"scope"`
	Layout          string   `json:"layout"`
	State           string   `json:"state"`
	Coverage        string   `json:"coverage"`
	ObservedEntries int      `json:"observedEntries"`
	SkippedFolders  int      `json:"skippedFolders,omitempty"`
	Path            string   `json:"path,omitempty"`
	StoppedAt       string   `json:"stoppedAt,omitempty"`
	Skipped         []string `json:"skipped,omitempty"`
}
type SkillView struct {
	Alias        string `json:"alias"`
	Root         string `json:"root"`
	State        string `json:"state"`
	Metadata     string `json:"metadata"`
	File         string `json:"file,omitempty"`
	Content      string `json:"content,omitempty"`
	Ownership    string `json:"ownership"`
	Discovery    string `json:"discovery"`
	DirectoryID  string `json:"directoryId,omitempty"`
	DeclaredName string `json:"declaredName,omitempty"`
	Path         string `json:"path,omitempty"`
	LinkTarget   string `json:"linkTarget,omitempty"`
}
type Group struct {
	By         string   `json:"by"`
	Members    []string `json:"members"`
	Comparison string   `json:"comparison"`
	Value      string   `json:"value,omitempty"`
}
type Report struct {
	SchemaVersion         int         `json:"schemaVersion"`
	Trust                 string      `json:"trust"`
	Discovery             string      `json:"discovery"`
	Ownership             string      `json:"ownership"`
	ComparisonScope       string      `json:"comparisonScope"`
	Coverage              string      `json:"coverage"`
	Redacted              bool        `json:"redacted"`
	CandidateObservations int         `json:"candidateObservations"`
	ReadableInstallations int         `json:"readableInstallations"`
	UniqueFiles           int         `json:"uniqueFiles"`
	UniqueContents        int         `json:"uniqueContents"`
	Roots                 []RootView  `json:"roots"`
	Skills                []SkillView `json:"skills"`
	Groups                []Group     `json:"groups"`
}

func Metadata(data []byte) (name, code string) {
	if len(data) > MaxFileBytes {
		return "", "file_limit"
	}
	if !utf8.Valid(data) {
		return "", "invalid_utf8"
	}
	lines := bytes.SplitN(data, []byte{'\n'}, 2)
	if strings.TrimSuffix(string(lines[0]), "\r") != "---" || len(lines) != 2 {
		return "", "frontmatter_missing"
	}
	rest := lines[1]
	end := -1
	offset := 0
	for _, line := range bytes.Split(rest, []byte{'\n'}) {
		if strings.TrimSuffix(string(line), "\r") == "---" {
			end = offset
			break
		}
		offset += len(line) + 1
		if offset > MaxFrontmatter {
			return "", "frontmatter_limit"
		}
	}
	if end < 0 {
		return "", "frontmatter_unclosed"
	}
	if end > MaxFrontmatter {
		return "", "frontmatter_limit"
	}
	var doc yaml.Node
	d := yaml.NewDecoder(bytes.NewReader(rest[:end]))
	if d.Decode(&doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return "", "frontmatter_invalid"
	}
	var extra yaml.Node
	if d.Decode(&extra) != io.EOF {
		return "", "frontmatter_invalid"
	}
	type item struct {
		n     *yaml.Node
		depth int
	}
	todo := []item{{&doc, 0}}
	count := 0
	for len(todo) > 0 {
		it := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		count++
		if count > 256 || it.depth > 8 {
			return "", "frontmatter_limit"
		}
		n := it.n
		if n.Kind == yaml.AliasNode || n.Anchor != "" {
			return "", "frontmatter_invalid"
		}
		if n.Kind == yaml.MappingNode {
			seen := map[string]bool{}
			for i := 0; i < len(n.Content); i += 2 {
				k := n.Content[i]
				key := strings.ToLower(k.Value)
				if k.Kind != yaml.ScalarNode || k.Tag != "!!str" || key == "<<" || seen[key] {
					return "", "frontmatter_invalid"
				}
				seen[key] = true
			}
		}
		for _, c := range n.Content {
			todo = append(todo, item{c, it.depth + 1})
		}
	}
	m := doc.Content[0]
	for i := 0; i < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		if strings.EqualFold(k.Value, "name") {
			if k.Value != "name" || v.Kind != yaml.ScalarNode || v.Tag != "!!str" || !safeName(v.Value) {
				return "", "name_invalid"
			}
			return v.Value, "supplied_name"
		}
	}
	return "", "name_missing"
}
func safeName(s string) bool {
	if len(s) == 0 || len(s) > 128 || strings.TrimSpace(s) != s {
		return false
	}
	for _, c := range s {
		if !unicode.IsGraphic(c) {
			return false
		}
	}
	return true
}

func Build(roots []Root, obs []Observation, private bool) Report {
	r := Report{SchemaVersion: 1, Trust: "filesystem_observations_untrusted_metadata", Discovery: "not_verified", Ownership: "unknown", ComparisonScope: "skill_md_bytes_only", Coverage: "complete_selected_scope", Redacted: !private, Roots: []RootView{}, Skills: []SkillView{}, Groups: []Group{}}
	for i, x := range roots {
		coverage := "complete_selected_scope"
		if x.Code != "observed" && x.Code != "missing" {
			coverage = "incomplete"
			r.Coverage = "incomplete"
		}
		v := RootView{Alias: fmt.Sprintf("root-%03d", i+1), Scope: x.Scope, Layout: x.Layout, State: x.Code, Coverage: coverage, ObservedEntries: x.Entries, SkippedFolders: len(x.Skipped)}
		if private {
			v.Path = x.Path
			v.StoppedAt = x.StoppedAt
			v.Skipped = x.Skipped
		}
		r.Roots = append(r.Roots, v)
	}
	files := map[string]int{}
	contents := map[[32]byte][]int{}
	names := make([]string, len(obs))
	contentIDs := make([]string, len(obs))
	fileIDs := make([]string, len(obs))
	changed := map[string]bool{}
	first := map[string][]byte{}
	for _, o := range obs {
		if o.Code == "observed" {
			if b, ok := first[o.FileKey]; ok && !bytes.Equal(b, o.Data) {
				changed[o.FileKey] = true
			}
			first[o.FileKey] = o.Data
		}
	}
	for i, o := range obs {
		code := o.Code
		if changed[o.FileKey] && code == "observed" {
			code = "changed_during_scan"
		}
		v := SkillView{Alias: fmt.Sprintf("skill-%03d", i+1), Root: fmt.Sprintf("root-%03d", o.Root+1), State: code, Metadata: "not_read", Ownership: "unknown", Discovery: "not_verified"}
		if code == "observed" {
			r.ReadableInstallations++
			names[i], v.Metadata = Metadata(o.Data)
			if v.Metadata != "supplied_name" {
				r.Coverage = "incomplete"
				r.Roots[o.Root].Coverage = "incomplete"
			}
			f, ok := files[o.FileKey]
			if !ok {
				r.UniqueFiles++
				f = r.UniqueFiles
				files[o.FileKey] = f
			}
			v.File = fmt.Sprintf("file-%03d", f)
			fileIDs[i] = v.File
			sum := sha256.Sum256(o.Data)
			matched := -1
			for _, j := range contents[sum] {
				if bytes.Equal(obs[j].Data, o.Data) {
					matched = j
					break
				}
			}
			if matched < 0 {
				r.UniqueContents++
				v.Content = fmt.Sprintf("content-%03d", r.UniqueContents)
				contents[sum] = append(contents[sum], i)
			} else {
				v.Content = contentIDs[matched]
			}
			contentIDs[i] = v.Content
		} else {
			r.Coverage = "incomplete"
			r.Roots[o.Root].Coverage = "incomplete"
		}
		if private {
			v.DirectoryID = o.DirectoryID
			v.DeclaredName = names[i]
			v.Path = o.Path
			v.LinkTarget = o.LinkTarget
		}
		r.Skills = append(r.Skills, v)
	}
	r.CandidateObservations = len(obs)
	for _, by := range []string{"directory_id", "declared_name", "content"} {
		keys := []string{}
		members := map[string][]int{}
		for i, o := range obs {
			key := o.DirectoryID
			if by == "declared_name" {
				key = names[i]
			}
			if by == "content" {
				key = contentIDs[i]
			}
			if key == "" {
				continue
			}
			if len(members[key]) == 0 {
				keys = append(keys, key)
			}
			members[key] = append(members[key], i)
		}
		for _, key := range keys {
			indices := members[key]
			if len(indices) < 2 {
				continue
			}
			g := Group{By: by, Members: []string{}, Comparison: "same_file_aliases"}
			f, c := fileIDs[indices[0]], contentIDs[indices[0]]
			unknown, different, differentFile := false, false, false
			for _, i := range indices {
				g.Members = append(g.Members, r.Skills[i].Alias)
				unknown = unknown || contentIDs[i] == ""
				different = different || contentIDs[i] != c
				differentFile = differentFile || fileIDs[i] != f
			}
			if differentFile {
				g.Comparison = "byte_identical"
			}
			if different {
				g.Comparison = "content_difference"
			}
			if unknown {
				g.Comparison = "unknown"
			}
			if private && by != "content" {
				g.Value = key
			}
			r.Groups = append(r.Groups, g)
		}
	}
	return r
}

const MaxDescriptionRunes = 280

func Description(data []byte) string {
	if _, code := Metadata(data); code != "supplied_name" {
		return ""
	}
	rest := bytes.SplitN(data, []byte{'\n'}, 2)[1]
	end := 0
	for _, line := range bytes.Split(rest, []byte{'\n'}) {
		if strings.TrimSuffix(string(line), "\r") == "---" {
			break
		}
		end += len(line) + 1
	}
	var doc yaml.Node
	if yaml.Unmarshal(rest[:min(end, len(rest))], &doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return ""
	}
	m := doc.Content[0]
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		if k.Value == "description" && v.Kind == yaml.ScalarNode && v.Tag == "!!str" {
			return plainLine(v.Value)
		}
	}
	return ""
}

func plainLine(s string) string {
	var b strings.Builder
	space := false
	n := 0
	for _, c := range s {
		if !unicode.IsGraphic(c) || unicode.IsSpace(c) {
			space = b.Len() > 0
			continue
		}
		if n >= MaxDescriptionRunes {
			return strings.TrimSpace(b.String()) + "…"
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(c)
		n++
	}
	return b.String()
}
