package main

import (
	"bytes"
	"path"
	"strings"
)

type lang string

const (
	langNone   lang = ""
	langGo     lang = "go"
	langShell  lang = "shell"
	langYAML   lang = "yaml"
	langPython lang = "python"
	langJS     lang = "js"
	langSwift  lang = "swift"
	langCSS    lang = "css"
	langHTML   lang = "html"
)

type comment struct {
	start, end int
	text       string
	required   string
}

func languageOf(name string, src []byte) lang {
	switch path.Ext(name) {
	case ".go":
		return langGo
	case ".sh", ".bash":
		return langShell
	case ".yml", ".yaml":
		if strings.HasPrefix(name, ".github/") {
			return langYAML
		}
	case ".py":
		return langPython
	case ".js", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".jsx":
		return langJS
	case ".swift":
		return langSwift
	case ".css":
		return langCSS
	case ".html", ".htm":
		return langHTML
	case "":
		first, _, _ := bytes.Cut(src, []byte("\n"))
		if bytes.HasPrefix(first, []byte("#!")) {
			switch {
			case bytes.Contains(first, []byte("python")):
				return langPython
			case bytes.Contains(first, []byte("sh")):
				return langShell
			case bytes.Contains(first, []byte("node")):
				return langJS
			}
		}
	}
	return langNone
}

func commentsOf(l lang, src []byte) []comment {
	switch l {
	case langGo:
		return goComments(src)
	case langShell:
		return shellComments(src)
	case langYAML:
		return yamlComments(src)
	case langPython:
		return pythonComments(src)
	case langJS:
		return cComments(src, cOptions{lineComments: true, regex: true, templates: true})
	case langSwift:
		return cComments(src, cOptions{lineComments: true, nested: true, tripleQuotes: true})
	case langCSS:
		return cComments(src, cOptions{})
	case langHTML:
		return htmlComments(src)
	}
	return nil
}

func withText(src []byte, cs []comment) []comment {
	for i := range cs {
		cs[i].text = string(src[cs[i].start:cs[i].end])
	}
	return cs
}

func isExemptPath(name string) bool {
	for _, part := range strings.Split(name, "/") {
		switch part {
		case "testdata", "fixtures", "node_modules", "vendor", "third_party", "LICENSES":
			return true
		}
	}
	return false
}

func isGeneratedSource(src []byte) bool {
	head := src
	if len(head) > 2048 {
		head = head[:2048]
	}
	for _, line := range bytes.Split(head, []byte("\n")) {
		t := string(bytes.TrimSpace(line))
		if strings.Contains(t, "Code generated") && strings.Contains(t, "DO NOT EDIT") {
			return true
		}
		if strings.Contains(t, "@generated") {
			return true
		}
	}
	return false
}

func controlProbe() int { return 1 } // failing control for the comment check
