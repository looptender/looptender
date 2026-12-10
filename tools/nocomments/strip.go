package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

type tally map[string]int

func runStrip(w io.Writer, files []string) error {
	removed, kept := tally{}, tally{}
	for _, name := range files {
		src, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		l := languageOf(name, src)
		if l == langNone || isExemptPath(name) || isGeneratedSource(src) {
			continue
		}
		out, r, k := stripSource(name, l, src)
		for key, n := range r {
			removed[key] += n
		}
		for key, n := range k {
			kept[key] += n
		}
		if !bytes.Equal(out, src) {
			info, err := os.Stat(name)
			if err != nil {
				return err
			}
			if err := os.WriteFile(name, out, info.Mode().Perm()); err != nil {
				return err
			}
		}
	}
	printTally(w, "removed", removed)
	printTally(w, "kept", kept)
	return nil
}

func printTally(w io.Writer, label string, t tally) {
	keys := make([]string, 0, len(t))
	for k := range t {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(w, "%s\t%s\t%d\n", label, k, t[k])
	}
}

func stripSource(name string, l lang, src []byte) ([]byte, tally, tally) {
	jsx := strings.HasSuffix(name, ".tsx") || strings.HasSuffix(name, ".jsx")
	removed, kept := tally{}, tally{}
	var drop []comment
	for _, c := range commentsOf(l, src) {
		if reason := requiredReason(l, src, c); reason != "" {
			kept[string(l)+"\t"+reason]++
			continue
		}
		removed[string(l)]++
		if jsx {
			c = widenJSXComment(src, c)
		}
		drop = append(drop, c)
	}
	buf := append([]byte(nil), src...)
	for i := len(drop) - 1; i >= 0; i-- {
		buf = removeComment(buf, drop[i])
	}
	return buf, removed, kept
}

func removeComment(buf []byte, c comment) []byte {
	lineStart := bytes.LastIndexByte(buf[:c.start], '\n') + 1
	lineEnd := len(buf)
	if k := bytes.IndexByte(buf[c.end:], '\n'); k >= 0 {
		lineEnd = c.end + k
	}
	before := buf[lineStart:c.start]
	after := buf[c.end:lineEnd]
	blankBefore := len(bytes.TrimSpace(before)) == 0
	blankAfter := len(bytes.TrimSpace(after)) == 0
	switch {
	case blankBefore && blankAfter:
		return removeLines(buf, lineStart, lineEnd)
	case blankAfter:
		cut := lineStart + len(bytes.TrimRight(before, " \t"))
		return splice(buf, cut, lineEnd, nil)
	case blankBefore:
		rest := c.end + (len(after) - len(bytes.TrimLeft(after, " \t")))
		return splice(buf, c.start, rest, nil)
	default:
		left := lineStart + len(bytes.TrimRight(before, " \t"))
		right := c.end + (len(after) - len(bytes.TrimLeft(after, " \t")))
		joint := []byte(nil)
		if left < c.start && right > c.end || isIdent(buf[left-1]) && isIdent(buf[right]) {
			joint = []byte(" ")
		}
		return splice(buf, left, right, joint)
	}
}

func removeLines(buf []byte, start, end int) []byte {
	if end < len(buf) {
		end++
	}
	prevBlank := start == 0 || isBlankLineEndingAt(buf, start)
	if prevBlank {
		if k := bytes.IndexByte(buf[end:], '\n'); k >= 0 && len(bytes.TrimSpace(buf[end:end+k])) == 0 {
			end += k + 1
		}
	}
	return splice(buf, start, end, nil)
}

func isBlankLineEndingAt(buf []byte, start int) bool {
	if start < 2 {
		return start == 1
	}
	prev := bytes.LastIndexByte(buf[:start-1], '\n') + 1
	return len(bytes.TrimSpace(buf[prev:start-1])) == 0
}

func splice(buf []byte, from, to int, insert []byte) []byte {
	out := make([]byte, 0, len(buf)-(to-from)+len(insert))
	out = append(out, buf[:from]...)
	out = append(out, insert...)
	return append(out, buf[to:]...)
}

func widenJSXComment(src []byte, c comment) comment {
	lineStart := bytes.LastIndexByte(src[:c.start], '\n') + 1
	lineEnd := len(src)
	if k := bytes.IndexByte(src[c.end:], '\n'); k >= 0 {
		lineEnd = c.end + k
	}
	before := bytes.TrimSpace(src[lineStart:c.start])
	after := bytes.TrimSpace(src[c.end:lineEnd])
	if string(before) != "{" || string(after) != "}" {
		return c
	}
	c.start = lineStart + bytes.IndexByte(src[lineStart:c.start], '{')
	c.end = c.end + bytes.IndexByte(src[c.end:lineEnd], '}') + 1
	return c
}
