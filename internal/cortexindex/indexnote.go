package cortexindex

import (
	"strconv"
	"strings"
)

const IndexNoteKey = "memory_index"

type IndexSource struct {
	Path    string `json:"path"`
	Targets int    `json:"targets"`
}

type indexNote struct {
	path  string
	links []link
}

func IsIndexNote(content []byte) bool {
	front, ok := frontMatterLines(content)
	if !ok {
		return false
	}
	for _, raw := range front {
		k, v, found := strings.Cut(raw, ":")
		if found && k == IndexNoteKey && strings.TrimSpace(v) == "true" {
			return true
		}
	}
	return false
}

func frontMatterLines(content []byte) ([]string, bool) {
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return nil, false
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return nil, false
	}
	return strings.Split(text[4:4+end], "\n"), true
}

func linkPath(l link, resolve func(string) string) (string, bool) {
	if l.wiki {
		if p := resolve(l.target); p != "" {
			return p, true
		}
		return slug(l.target) + ".md", true
	}
	rel, _, ok := localTarget(l.target)
	return rel, ok
}

func indexNotes(index []byte, files []File) []indexNote {
	content := map[string][]byte{}
	for _, f := range files {
		content[f.Path] = f.Content
	}
	resolve := NoteResolver(files)
	links, _ := parseIndex(index)
	seen := map[string]bool{}
	var out []indexNote
	for _, l := range links {
		p, ok := linkPath(l, resolve)
		if !ok || seen[p] || p == IndexName || strings.Contains(p, "/") {
			continue
		}
		seen[p] = true
		body, found := content[p]
		if !found || !IsIndexNote(body) {
			continue
		}
		front, _ := frontMatterLines(body)
		lines := strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n")
		for i := 0; i < len(front)+2 && i < len(lines); i++ {
			lines[i] = ""
		}
		for i, line := range lines {
			if !pointerLine(line) {
				lines[i] = ""
			}
		}
		noteLinks, _ := parseIndex([]byte(strings.Join(lines, "\n")))
		out = append(out, indexNote{path: p, links: noteLinks})
	}
	return out
}

func pointerLine(line string) bool {
	t := strings.TrimLeft(line, " \t")
	return strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") || strings.HasPrefix(t, "+ ")
}

func ListingIndexNotes(index []byte, files []File) map[string]bool {
	present := map[string]bool{}
	for _, f := range files {
		present[f.Path] = true
	}
	resolve := NoteResolver(files)
	out := map[string]bool{}
	for _, n := range indexNotes(index, files) {
		for _, l := range n.links {
			if p, ok := linkPath(l, resolve); ok && p != n.path && p != IndexName && present[p] {
				out[n.path] = true
				break
			}
		}
	}
	return out
}

func ListedInIndexNotes(index []byte, files []File) map[string]string {
	resolve := NoteResolver(files)
	main := map[string]bool{IndexName: true}
	for _, t := range IndexTargets(index, files) {
		main[t.Path] = true
	}
	out := map[string]string{}
	for _, n := range indexNotes(index, files) {
		for _, l := range n.links {
			p, ok := linkPath(l, resolve)
			if !ok || main[p] || p == n.path || p == IndexName || out[p] != "" {
				continue
			}
			out[p] = n.path
		}
	}
	return out
}

func missingInIndexNote(n indexNote, l link) string {
	return n.path + " line " + strconv.Itoa(l.line) + " links " + l.target + ", which is not in the memory directory"
}
