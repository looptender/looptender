package main

import (
	"bytes"
	"regexp"
	"strings"
)

var heredocStart = regexp.MustCompile(`^<<(-?)[ \t]*(['"]?)([A-Za-z_][A-Za-z0-9_]*)(['"]?)`)

func shellComments(src []byte) []comment {
	var out []comment
	var pending []heredoc
	i := 0
	quote := byte(0)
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
		case c == '<' && !bytes.HasPrefix(src[i:], []byte("<<<")) && heredocStart.Match(src[i:]):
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

func yamlComments(src []byte) []comment {
	var out []comment
	offset := 0
	for _, line := range bytes.SplitAfter(src, []byte("\n")) {
		if start := yamlCommentStart(line); start >= 0 {
			end := len(bytes.TrimRight(line, "\r\n"))
			out = append(out, comment{start: offset + start, end: offset + end})
		}
		offset += len(line)
	}
	return withText(src, out)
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
