package main

import (
	"bytes"
	"regexp"
	"strings"
)

var (
	goDirective     = regexp.MustCompile(`^//(go:[a-z]|nolint\b|line |export |extern |\+build\b|lint:)`)
	goBlockLine     = regexp.MustCompile(`^/\*line `)
	jsDirective     = regexp.MustCompile(`^(///\s*<reference\b|//\s*@ts-|/[/*]\s*(eslint|prettier-ignore|global\b|jshint|istanbul|c8\b|biome-ignore)|/\*!|/\*\*?\s*@(license|preserve)\b|/[/*]\s*#\s*source(Mapping)?URL=)`)
	swiftDirective  = regexp.MustCompile(`^//\s*(swift-tools-version|swiftlint:|swift-format-ignore)`)
	cssDirective    = regexp.MustCompile(`^/\*(!|\s*(stylelint-|@license\b|prettier-ignore))`)
	hashDirective   = regexp.MustCompile(`^#\s*(shellcheck\s|yaml-language-server:|noqa\b|type:\s|pragma\b|pylint:|fmt:\s|mypy:|pyright:|ruff:|-\*-.*coding)`)
	pinnedVersion   = regexp.MustCompile(`^#\s*v?\d+(\.\d+)*\S*\s*$`)
	usesLine        = regexp.MustCompile(`^\s*(-\s+)?uses:\s*\S+@[0-9a-f]{40}\s*#`)
	spdx            = regexp.MustCompile(`SPDX-License-Identifier:`)
	htmlConditional = regexp.MustCompile(`^<!--\s*\[if\b`)
)

func requiredReason(l lang, src []byte, c comment) string {
	if c.required != "" {
		return c.required
	}
	t := c.text
	if c.start == 0 && strings.HasPrefix(t, "#!") {
		return "shebang"
	}
	if spdx.MatchString(t) {
		return "licence marker"
	}
	if strings.Contains(t, "Code generated") && strings.Contains(t, "DO NOT EDIT") {
		return "generated-file marker"
	}
	switch l {
	case langGo:
		if goDirective.MatchString(t) || goBlockLine.MatchString(t) {
			return "toolchain directive"
		}
	case langJS:
		if jsDirective.MatchString(t) {
			return "tool directive"
		}
	case langSwift:
		if swiftDirective.MatchString(t) {
			return "tool directive"
		}
	case langCSS:
		if cssDirective.MatchString(t) {
			return "tool directive"
		}
	case langHTML:
		if htmlConditional.MatchString(t) {
			return "tool directive"
		}
		if jsDirective.MatchString(t) || cssDirective.MatchString(t) {
			return "tool directive"
		}
	case langShell, langPython, langYAML:
		if hashDirective.MatchString(t) {
			return "tool directive"
		}
		if l == langYAML && pinnedVersion.MatchString(t) && usesLine.Match(lineAt(src, c.start)) {
			return "pinned action version"
		}
		if l == langPython && lineNumber(src, c.start) <= 2 && strings.Contains(t, "coding") {
			return "tool directive"
		}
	}
	return ""
}

func lineAt(src []byte, off int) []byte {
	start := bytes.LastIndexByte(src[:off], '\n') + 1
	end := bytes.IndexByte(src[off:], '\n')
	if end < 0 {
		return src[start:]
	}
	return src[start : off+end]
}

func lineNumber(src []byte, off int) int {
	return bytes.Count(src[:off], []byte("\n")) + 1
}
