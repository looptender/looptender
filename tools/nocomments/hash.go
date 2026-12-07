package main

import (
	"bytes"
	"regexp"
	"sort"
	"strings"
)

var heredocStart = regexp.MustCompile(`^<<(-?)[ \t]*(['"]?)([A-Za-z_][A-Za-z0-9_]*)(['"]?)`)

func shellComments(src []byte) []comment {
	var out []comment
	var pending []heredoc
	i := 0
	quote := byte(0)
	arith := 0
	for i < len(src) {
		c := src[i]
		if quote != 0 {
			switch {
			case c == '\\' && quote == '"':
				i += 2
			case c == quote:
				quote = 0
				i++
			default:
				i++
			}
			continue
		}
		switch {
		case c == '\\':
			i += 2
		case c == '\'' || c == '"' || c == '`':
			quote = c
			i++
		case c == '(' && i+1 < len(src) && src[i+1] == '(':
			arith++
			i += 2
		case c == ')' && i+1 < len(src) && src[i+1] == ')' && arith > 0:
			arith--
			i += 2
		case c == '<' && arith == 0 && !bytes.HasPrefix(src[i:], []byte("<<<")) && heredocStart.Match(src[i:]):
			m := heredocStart.FindSubmatch(src[i:])
			pending = append(pending, heredoc{word: string(m[3]), strip: len(m[1]) > 0})
			i += len(m[0])
		case c == '\n':
			i++
			for _, h := range pending {
				i = skipHeredoc(src, i, h)
			}
			pending = nil
		case c == '#' && (i == 0 || startsWord(src[i-1])):
			start := i
			for i < len(src) && src[i] != '\n' {
				i++
			}
			out = append(out, comment{start: start, end: i})
		default:
			i++
		}
	}
	return withText(src, out)
}

type heredoc struct {
	word  string
	strip bool
}

func skipHeredoc(src []byte, i int, h heredoc) int {
	for i < len(src) {
		end := bytes.IndexByte(src[i:], '\n')
		line := src[i:]
		next := len(src)
		if end >= 0 {
			line = src[i : i+end]
			next = i + end + 1
		}
		t := string(line)
		if h.strip {
			t = strings.TrimLeft(t, "\t")
		}
		i = next
		if t == h.word {
			break
		}
	}
	return i
}

func startsWord(c byte) bool {
	return strings.IndexByte(" \t\n;&|()", c) >= 0
}

var blockScalarStart = regexp.MustCompile(`^(\s*)(?:-\s+)?(?:([A-Za-z0-9_.-]+)\s*:\s*)?[|>][0-9+-]*\s*$`)

func yamlComments(src []byte) []comment {
	var out []comment
	lines := bytes.SplitAfter(src, []byte("\n"))
	offset := 0
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		start := yamlCommentStart(line)
		if start >= 0 {
			end := len(bytes.TrimRight(line, "\r\n"))
			out = append(out, comment{start: offset + start, end: offset + end})
		}
		head := line
		if start >= 0 {
			head = line[:start]
		}
		offset += len(line)
		m := blockScalarStart.FindSubmatch(bytes.TrimRight(head, "\r\n"))
		if m == nil {
			continue
		}
		indent := len(m[1])
		blockStart := offset
		for i+1 < len(lines) && inBlock(lines[i+1], indent) {
			i++
			offset += len(lines[i])
		}
		if string(m[2]) == "run" {
			out = append(out, dedentedShellComments(src[blockStart:offset], blockStart)...)
		}
	}
	return withText(src, out)
}

func inBlock(line []byte, indent int) bool {
	body := bytes.TrimRight(line, "\r\n")
	if len(bytes.TrimSpace(body)) == 0 {
		return true
	}
	return len(body)-len(bytes.TrimLeft(body, " ")) > indent
}

func dedentedShellComments(block []byte, base int) []comment {
	lines := bytes.SplitAfter(block, []byte("\n"))
	cut := -1
	for _, l := range lines {
		body := bytes.TrimRight(l, "\r\n")
		if len(bytes.TrimSpace(body)) == 0 {
			continue
		}
		n := len(body) - len(bytes.TrimLeft(body, " "))
		if cut < 0 || n < cut {
			cut = n
		}
	}
	if cut < 0 {
		return nil
	}
	var flat []byte
	var newStarts, oldStarts []int
	old := 0
	for _, l := range lines {
		drop := cut
		if lead := len(l) - len(bytes.TrimLeft(l, " ")); lead < drop {
			drop = lead
		}
		newStarts = append(newStarts, len(flat))
		oldStarts = append(oldStarts, old+drop)
		flat = append(flat, l[drop:]...)
		old += len(l)
	}
	mapBack := func(off int) int {
		k := sort.SearchInts(newStarts, off+1) - 1
		return base + oldStarts[k] + off - newStarts[k]
	}
	var out []comment
	for _, c := range shellComments(flat) {
		out = append(out, comment{start: mapBack(c.start), end: mapBack(c.end)})
	}
	return out
}

func yamlCommentStart(line []byte) int {
	quote := byte(0)
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			switch {
			case c == '\\' && quote == '"':
				i++
			case c == quote:
				quote = 0
			}
			continue
		}
		prev := byte(' ')
		if i > 0 {
			prev = line[i-1]
		}
		switch {
		case (c == '\'' || c == '"') && strings.IndexByte(" \t:[{,(=", prev) >= 0:
			quote = c
		case c == '#' && (prev == ' ' || prev == '\t' || i == 0):
			return i
		}
	}
	return -1
}

func pythonComments(src []byte) []comment {
	var out []comment
	i := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == '#':
			start := i
			for i < len(src) && src[i] != '\n' {
				i++
			}
			out = append(out, comment{start: start, end: i})
		case c == '\'' || c == '"':
			i = skipPythonString(src, i)
		default:
			i++
		}
	}
	return withText(src, out)
}

func skipPythonString(src []byte, i int) int {
	q := src[i]
	triple := i+2 < len(src) && src[i+1] == q && src[i+2] == q
	if triple {
		i += 3
		for i < len(src) {
			if src[i] == '\\' {
				i += 2
				continue
			}
			if src[i] == q && i+2 < len(src) && src[i+1] == q && src[i+2] == q {
				return i + 3
			}
			i++
		}
		return i
	}
	i++
	for i < len(src) {
		switch src[i] {
		case '\\':
			i += 2
			continue
		case q:
			return i + 1
		case '\n':
			return i
		}
		i++
	}
	return i
}

func htmlComments(src []byte) []comment {
	var out []comment
	lower := bytes.ToLower(src)
	i := 0
	for i < len(src) {
		switch {
		case bytes.HasPrefix(src[i:], []byte("<!--")):
			end := bytes.Index(src[i+4:], []byte("-->"))
			stop := len(src)
			if end >= 0 {
				stop = i + 4 + end + 3
			}
			out = append(out, comment{start: i, end: stop})
			i = stop
		case bytes.HasPrefix(lower[i:], []byte("<script")):
			i = embedded(src, lower, i, "</script", cOptions{lineComments: true, regex: true, templates: true}, &out)
		case bytes.HasPrefix(lower[i:], []byte("<style")):
			i = embedded(src, lower, i, "</style", cOptions{}, &out)
		default:
			i++
		}
	}
	return withText(src, out)
}

func embedded(src, lower []byte, i int, closing string, opt cOptions, out *[]comment) int {
	open := bytes.IndexByte(src[i:], '>')
	if open < 0 {
		return len(src)
	}
	body := i + open + 1
	end := bytes.Index(lower[body:], []byte(closing))
	stop := len(src)
	if end >= 0 {
		stop = body + end
	}
	for _, c := range cComments(src[body:stop], opt) {
		*out = append(*out, comment{start: body + c.start, end: body + c.end})
	}
	return stop
}
