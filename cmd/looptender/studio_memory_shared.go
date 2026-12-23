package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender-studio/studio"
)

const (
	studioSharedRulesFile    = "RULES.md"
	studioSharedReceiptsFile = "shared-owner-rules-record.md"
	studioSharedRulesToken   = "shared/memory/RULES.md"
	studioSharedMaxBytes     = 256 << 10
	studioSharedMaxRules     = 64
	studioSharedMaxSummary   = 300
	studioSharedMaxReceipts  = 64
	studioSharedMaxTitle     = 200
	studioSharedMaxRevision  = 32
)

var (
	studioSharedRuleLine     = regexp.MustCompile(`^(\d{1,3})\.\s+\*\*(.+?)\*\*\s*(.*)$`)
	studioSharedRevisionLine = regexp.MustCompile(`^Revision:\s*([0-9]+(?:\.[0-9]+)*)(?:\s*[—–-]+\s*(\d{4}-\d{2}-\d{2}))?`)
	studioSharedReceiptLine  = regexp.MustCompile(`^\s*[-*]\s+([0-9]+(?:\.[0-9]+)*)\s+[—–-]+\s+(.+?)\s+[—–-]+\s+(\d{4}-\d{2}-\d{2})\b`)
	studioSharedThreadID     = regexp.MustCompile(`^[a-z]+_[a-z0-9]+$`)
)

type studioSharedPaths struct {
	file     string
	forms    []string
	prefixes []string
	homes    []string
}

func studioSharedRulesPaths() (studioSharedPaths, bool) {
	choice, err := chooseCortexRoot()
	if err != nil || !filepath.IsAbs(choice.Path) {
		return studioSharedPaths{}, false
	}
	projects, err := cortexProjectsRoot()
	if err != nil {
		return studioSharedPaths{}, false
	}
	if choice.Source == cortexRootFromEnv {
		if info, err := os.Stat(projects); err != nil || !info.IsDir() {
			return studioSharedPaths{}, false
		}
	}
	roots := []string{filepath.Dir(filepath.Clean(choice.Path))}
	if resolved := filepath.Dir(projects); resolved != roots[0] {
		roots = append(roots, resolved)
	}
	out := studioSharedPaths{file: filepath.Join(roots[len(roots)-1], "shared", "memory", studioSharedRulesFile)}
	home, _ := os.UserHomeDir()
	for _, root := range roots {
		out.forms = append(out.forms, filepath.ToSlash(filepath.Join(root, "shared", "memory", studioSharedRulesFile)))
		out.prefixes = append(out.prefixes, filepath.ToSlash(root)+"/")
		if home != "" {
			if rel, err := filepath.Rel(home, root); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
				tilde := "~/" + filepath.ToSlash(rel)
				out.forms = append(out.forms, tilde+"/shared/memory/"+studioSharedRulesFile)
				out.prefixes = append(out.prefixes, tilde+"/")
			}
		}
	}
	if home != "" && filepath.IsAbs(home) {
		out.homes = append(out.homes, filepath.ToSlash(filepath.Clean(home))+"/")
		if resolved, err := filepath.EvalSymlinks(home); err == nil && filepath.Clean(resolved) != filepath.Clean(home) {
			out.homes = append(out.homes, filepath.ToSlash(filepath.Clean(resolved))+"/")
		}
		sort.SliceStable(out.homes, func(i, j int) bool { return len(out.homes[i]) > len(out.homes[j]) })
	}
	sort.SliceStable(out.forms, func(i, j int) bool { return len(out.forms[i]) > len(out.forms[j]) })
	sort.SliceStable(out.prefixes, func(i, j int) bool { return len(out.prefixes[i]) > len(out.prefixes[j]) })
	return out, true
}

func (p studioSharedPaths) isRules(target string) bool {
	for _, f := range p.forms {
		if target == f {
			return true
		}
	}
	return false
}

func (p studioSharedPaths) mark(text string) (string, bool) {
	found := false
	for _, f := range p.forms {
		if !strings.Contains(text, f) {
			continue
		}
		found = true
		link := regexp.MustCompile(`\[([^\]\n]*)\]\(` + regexp.QuoteMeta(f) + `\)`)
		text = link.ReplaceAllString(text, "$1 ("+studioSharedRulesToken+")")
		text = strings.ReplaceAll(text, f, studioSharedRulesToken)
	}
	return text, found
}

func (p studioSharedPaths) trim(text string) string {
	for _, prefix := range p.prefixes {
		text = strings.ReplaceAll(text, prefix, "")
	}
	for _, home := range p.homes {
		text = strings.ReplaceAll(text, home, "~/")
	}
	return text
}

func studioSharedRulesAbsent(file string) bool {
	for p := file; ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err == nil {
			return p != file && info.IsDir()
		}
		if !os.IsNotExist(err) || p == filepath.Dir(p) {
			return false
		}
	}
}

func (m *studioMemory) MemoryShared(_ context.Context) (json.RawMessage, error) {
	paths, ok := studioSharedRulesPaths()
	if !ok {
		return nil, errStudioMemoryShareRead
	}
	data, err := readCortexRecordFile(paths.file, studioSharedMaxBytes)
	if err != nil {
		if studioSharedRulesAbsent(paths.file) {
			return nil, errStudioMemoryNoShared
		}
		return nil, errStudioMemoryShareRead
	}
	doc := parseStudioSharedRules(data, paths)
	doc.SchemaVersion = studioSchemaVersion
	doc.ReadAt = m.now().UTC().Truncate(time.Second)
	doc.File = studioSharedRulesFile
	if info, err := os.Lstat(paths.file); err == nil {
		doc.ModifiedAt = info.ModTime().UTC().Truncate(time.Second)
	} else {
		doc.ModifiedAt = doc.ReadAt
	}
	links, _ := m.links()
	for _, p := range links.projects {
		if p.unread {
			continue
		}
		raw, err := readCortexRecordFile(filepath.Join(p.dir, studioSharedReceiptsFile), studioSharedMaxBytes)
		if err != nil {
			continue
		}
		doc.Receipts = &studio.SharedReceipts{File: studioSharedReceiptsFile, Projects: parseStudioSharedReceipts(raw)}
		break
	}
	return studioMemoryJSON(doc, nil)
}

func parseStudioSharedRules(data []byte, paths studioSharedPaths) studio.MemoryShared {
	doc := studio.MemoryShared{Rules: []studio.SharedRule{}}
	lines := strings.Split(strings.ReplaceAll(strings.ToValidUTF8(string(data), ""), "\r\n", "\n"), "\n")
	var intro []string
	inIntro := true
	var cur *studio.SharedRule
	var body []string
	flush := func() {
		if cur == nil {
			return
		}
		cur.Text = studioClip(strings.TrimSpace(paths.trim(strings.Join(body, "\n"))), studioMemoryMaxClaim)
		cur.Summary = studioSharedSummary(cur.Text)
		if len(doc.Rules) == studioSharedMaxRules {
			doc.Omitted++
		} else {
			doc.Rules = append(doc.Rules, *cur)
		}
		cur, body = nil, nil
	}
	for _, line := range lines {
		if doc.Title == "" && strings.HasPrefix(line, "# ") {
			doc.Title = studioClip(strings.TrimSpace(paths.trim(strings.TrimPrefix(line, "# "))), studioSharedMaxTitle)
			continue
		}
		if doc.Revision == "" {
			if m := studioSharedRevisionLine.FindStringSubmatch(line); m != nil {
				doc.Revision, doc.RevisedOn = studioClip(m[1], studioSharedMaxRevision), m[2]
				continue
			}
		}
		if m := studioSharedRuleLine.FindStringSubmatch(line); m != nil {
			flush()
			inIntro = false
			n, _ := strconv.Atoi(m[1])
			cur = &studio.SharedRule{Number: n, Title: studioClip(strings.TrimRight(strings.TrimSpace(paths.trim(m[2])), ".:"), studioSharedMaxTitle)}
			body = []string{m[3]}
			continue
		}
		if strings.HasPrefix(line, "#") {
			flush()
			inIntro = false
			continue
		}
		if cur != nil {
			body = append(body, line)
		} else if inIntro {
			intro = append(intro, line)
		}
	}
	flush()
	doc.Intro = studioClip(strings.TrimSpace(paths.trim(strings.Join(intro, "\n"))), studioMemoryMaxClaim)
	return doc
}

func studioSharedSummary(text string) string {
	first := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(line, "-* "))
		if line != "" {
			first = line
			break
		}
	}
	first = strings.NewReplacer("**", "", "`", "").Replace(first)
	for i := 0; i < len(first); i++ {
		if first[i] != '.' || i+2 >= len(first) || first[i+1] != ' ' {
			continue
		}
		next, _ := utf8.DecodeRuneInString(first[i+2:])
		if unicode.IsUpper(next) || next == '"' || next == '“' {
			first = first[:i+1]
			break
		}
	}
	if utf8.RuneCountInString(first) > studioSharedMaxSummary {
		runes := []rune(first)
		first = strings.TrimSpace(string(runes[:studioSharedMaxSummary-1])) + "…"
	}
	return first
}

func parseStudioSharedReceipts(data []byte) []studio.SharedReceipt {
	latest := map[string]studio.SharedReceipt{}
	var order []string
	for _, line := range strings.Split(strings.ToValidUTF8(string(data), ""), "\n") {
		m := studioSharedReceiptLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		words := strings.Fields(m[2])
		if n := len(words); n > 1 && studioSharedThreadID.MatchString(words[n-1]) {
			words = words[:n-1]
		}
		project := strings.Join(words, " ")
		if project == "" || utf8.RuneCountInString(project) > 80 {
			continue
		}
		r := studio.SharedReceipt{Project: project, Revision: m[1], ReadOn: m[3]}
		key := strings.ToLower(project)
		prev, seen := latest[key]
		if !seen {
			if len(order) == studioSharedMaxReceipts {
				continue
			}
			order = append(order, key)
		}
		if !seen || studioSharedNewer(r, prev) {
			latest[key] = r
		}
	}
	out := make([]studio.SharedReceipt, 0, len(order))
	for _, k := range order {
		out = append(out, latest[k])
	}
	return out
}

func studioSharedNewer(a, b studio.SharedReceipt) bool {
	if c := studioCompareRevision(a.Revision, b.Revision); c != 0 {
		return c > 0
	}
	return a.ReadOn > b.ReadOn
}

func studioCompareRevision(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			if x > y {
				return 1
			}
			return -1
		}
	}
	return 0
}
