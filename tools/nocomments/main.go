package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const allowlistFile = "scripts/comment-allowlist.txt"

const usage = `usage:
  nocomments check BASE HEAD   fail when BASE...HEAD adds a comment line
  nocomments list FILE...      print every comment and whether it is required
  nocomments strip FILE...     remove every comment that is not required, in place`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	code := 0
	switch os.Args[1] {
	case "check":
		if len(os.Args) != 4 {
			fmt.Fprintln(os.Stderr, usage)
			os.Exit(2)
		}
		code, err = runCheck(os.Stdout, os.Args[2], os.Args[3])
	case "list":
		err = runList(os.Stdout, os.Args[2:])
	case "strip":
		err = runStrip(os.Stdout, os.Args[2:])
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "nocomments:", err)
		os.Exit(2)
	}
	os.Exit(code)
}

type finding struct {
	path string
	line int
	lang lang
	text string
}

func runCheck(w io.Writer, base, head string) (int, error) {
	allow, err := readAllowlist(head)
	if err != nil {
		return 0, err
	}
	diff, err := git("diff", "-U0", "--no-color", "-M", "--diff-filter=AMR", base+"..."+head)
	if err != nil {
		return 0, err
	}
	var findings []finding
	for name, lines := range addedLines(diff) {
		if isExemptPath(name) || allowed(allow, name) {
			continue
		}
		src, err := git("show", head+":"+name)
		if err != nil {
			return 0, err
		}
		findings = append(findings, addedComments(name, src, lines)...)
	}
	sort.Slice(findings, func(i, j int) bool {
		if findings[i].path != findings[j].path {
			return findings[i].path < findings[j].path
		}
		return findings[i].line < findings[j].line
	})
	for _, f := range findings {
		fmt.Fprintf(w, "%s:%d: added %s comment: %s\n", f.path, f.line, f.lang, f.text)
	}
	if len(findings) > 0 {
		fmt.Fprintf(w, "\n%d added comment line(s). This project keeps no comments in code: use clear names, and put explanations in docs/ or the pull request. Toolchain directives, shebangs, licence and generated-file markers are allowed; see CONTRIBUTING.md.\n", len(findings))
		return 1, nil
	}
	fmt.Fprintln(w, "No comment lines added.")
	return 0, nil
}

func addedComments(name string, src []byte, lines map[int]bool) []finding {
	l := languageOf(name, src)
	if l == langNone || isGeneratedSource(src) {
		return nil
	}
	var out []finding
	seen := map[int]bool{}
	for _, c := range commentsOf(l, src) {
		if requiredReason(l, src, c) != "" {
			continue
		}
		first := lineNumber(src, c.start)
		texts := strings.Split(c.text, "\n")
		for k, t := range texts {
			n := first + k
			if lines[n] && !seen[n] {
				seen[n] = true
				out = append(out, finding{path: name, line: n, lang: l, text: strings.TrimSpace(t)})
			}
		}
	}
	return out
}

var hunkHeader = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

func addedLines(diff []byte) map[string]map[int]bool {
	out := map[string]map[int]bool{}
	var current string
	sc := bufio.NewScanner(bytes.NewReader(diff))
	sc.Buffer(make([]byte, 1024*1024), 64*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "+++ "):
			current = ""
			if strings.HasPrefix(line, "+++ b/") {
				current = strings.TrimPrefix(line, "+++ b/")
			}
		case strings.HasPrefix(line, "@@ ") && current != "":
			m := hunkHeader.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			start, _ := strconv.Atoi(m[1])
			count := 1
			if m[2] != "" {
				count, _ = strconv.Atoi(m[2])
			}
			if out[current] == nil {
				out[current] = map[int]bool{}
			}
			for n := start; n < start+count; n++ {
				out[current][n] = true
			}
		}
	}
	return out
}

func readAllowlist(head string) ([]string, error) {
	data, err := git("show", head+":"+allowlistFile)
	if err != nil {
		return nil, nil
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out, nil
}

func allowed(patterns []string, name string) bool {
	for _, p := range patterns {
		if strings.HasSuffix(p, "/") && strings.HasPrefix(name, p) {
			return true
		}
		if ok, _ := path.Match(p, name); ok {
			return true
		}
	}
	return false
}

func git(args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func runList(w io.Writer, files []string) error {
	for _, name := range files {
		src, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		l := languageOf(name, src)
		for _, c := range commentsOf(l, src) {
			reason := requiredReason(l, src, c)
			if reason == "" {
				reason = "removable"
			}
			first, _, _ := strings.Cut(c.text, "\n")
			fmt.Fprintf(w, "%s:%d\t%s\t%s\t%s\n", name, lineNumber(src, c.start), l, reason, first)
		}
	}
	return nil
}
