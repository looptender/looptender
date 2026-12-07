package main

import "strings"

type cOptions struct {
	lineComments bool
	nested       bool
	regex        bool
	templates    bool
	tripleQuotes bool
}

type cLexer struct {
	src  []byte
	i    int
	opt  cOptions
	out  []comment
	prev byte
	word string
}

func cComments(src []byte, opt cOptions) []comment {
	lx := &cLexer{src: src, opt: opt}
	lx.code(false)
	return withText(src, lx.out)
}

func (lx *cLexer) peek(k int) byte {
	if lx.i+k < len(lx.src) {
		return lx.src[lx.i+k]
	}
	return 0
}

func (lx *cLexer) code(inBrace bool) {
	depth := 0
	for lx.i < len(lx.src) {
		c := lx.src[lx.i]
		switch {
		case c == '/' && lx.peek(1) == '/' && lx.opt.lineComments:
			lx.lineComment()
		case c == '/' && lx.peek(1) == '*':
			lx.blockComment()
		case c == '"' && lx.opt.tripleQuotes && lx.peek(1) == '"' && lx.peek(2) == '"':
			lx.tripleString()
		case c == '"' || c == '\'':
			lx.quoted(c)
		case c == '`' && lx.opt.templates:
			lx.i++
			lx.template()
		case c == '/' && lx.opt.regex && lx.regexAllowed():
			lx.regexLiteral()
		case c == '{':
			depth++
			lx.advance()
		case c == '}':
			if inBrace && depth == 0 {
				lx.i++
				return
			}
			depth--
			lx.advance()
		default:
			lx.advance()
		}
	}
}

func (lx *cLexer) advance() {
	c := lx.src[lx.i]
	lx.i++
	if isSpace(c) {
		return
	}
	if isIdent(c) {
		if !isIdent(lx.prev) {
			lx.word = ""
		}
		lx.word += string(c)
	} else {
		lx.word = ""
	}
	lx.prev = c
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

func isIdent(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
}

var regexKeywords = map[string]bool{"return": true, "typeof": true, "case": true, "in": true, "of": true, "new": true, "delete": true, "void": true, "throw": true, "yield": true, "await": true, "else": true, "do": true}

func (lx *cLexer) regexAllowed() bool {
	if lx.prev == 0 {
		return true
	}
	if isIdent(lx.prev) {
		return regexKeywords[lx.word]
	}
	return strings.IndexByte(")]}", lx.prev) < 0
}

func (lx *cLexer) lineComment() {
	start := lx.i
	for lx.i < len(lx.src) && lx.src[lx.i] != '\n' {
		lx.i++
	}
	lx.out = append(lx.out, comment{start: start, end: lx.i})
}

func (lx *cLexer) blockComment() {
	start := lx.i
	lx.i += 2
	depth := 1
	for lx.i < len(lx.src) && depth > 0 {
		switch {
		case lx.src[lx.i] == '*' && lx.peek(1) == '/':
			depth--
			lx.i += 2
		case lx.opt.nested && lx.src[lx.i] == '/' && lx.peek(1) == '*':
			depth++
			lx.i += 2
		default:
			lx.i++
		}
	}
	lx.out = append(lx.out, comment{start: start, end: lx.i})
}

func (lx *cLexer) quoted(q byte) {
	lx.i++
	for lx.i < len(lx.src) {
		c := lx.src[lx.i]
		switch {
		case c == '\\':
			lx.i += 2
			continue
		case c == q:
			lx.i++
			lx.prev, lx.word = ')', ""
			return
		case c == '\n':
			lx.i++
			lx.prev, lx.word = ')', ""
			return
		}
		lx.i++
	}
}

func (lx *cLexer) tripleString() {
	lx.i += 3
	for lx.i < len(lx.src) {
		if lx.src[lx.i] == '\\' {
			lx.i += 2
			continue
		}
		if lx.src[lx.i] == '"' && lx.peek(1) == '"' && lx.peek(2) == '"' {
			lx.i += 3
			break
		}
		lx.i++
	}
	lx.prev, lx.word = ')', ""
}

func (lx *cLexer) template() {
	for lx.i < len(lx.src) {
		c := lx.src[lx.i]
		switch {
		case c == '\\':
			lx.i += 2
			continue
		case c == '`':
			lx.i++
			lx.prev, lx.word = ')', ""
			return
		case c == '$' && lx.peek(1) == '{':
			lx.i += 2
			lx.prev, lx.word = '{', ""
			lx.code(true)
			continue
		}
		lx.i++
	}
}

func (lx *cLexer) regexLiteral() {
	lx.i++
	inClass := false
	for lx.i < len(lx.src) {
		c := lx.src[lx.i]
		switch {
		case c == '\\':
			lx.i += 2
			continue
		case c == '\n':
			lx.prev, lx.word = ')', ""
			return
		case c == '[':
			inClass = true
		case c == ']':
			inClass = false
		case c == '/' && !inClass:
			lx.i++
			for lx.i < len(lx.src) && isIdent(lx.src[lx.i]) {
				lx.i++
			}
			lx.prev, lx.word = ')', ""
			return
		}
		lx.i++
	}
}
