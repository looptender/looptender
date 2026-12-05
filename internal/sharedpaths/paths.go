package sharedpaths

import (
	"bytes"
	"strconv"
	"strings"
	"unicode/utf8"
)

func validPath(p string) bool {
	if p == "" || len(p) > maxPathBytes || !utf8.ValidString(p) || strings.ContainsRune(p, 0) || strings.HasPrefix(p, "/") {
		return false
	}
	for _, c := range strings.Split(p, "/") {
		if c == "" || c == "." || c == ".." {
			return false
		}
	}
	return true
}
func attributePath(p string) bool {
	return p == ".gitattributes" || strings.HasSuffix(p, "/.gitattributes")
}
func below(p, root string) bool { return p == root || strings.HasPrefix(p, root+"/") }
func excluded(p string, roots []string) bool {
	for _, r := range roots {
		if below(p, r) {
			return true
		}
	}
	return false
}
func oid(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func mode(s string) bool {
	switch s {
	case "000000", "100644", "100755", "120000", "160000":
		return true
	}
	return false
}

// rawPaths accepts only the fixed --raw -z --no-renames --no-abbrev shape.
// Byte-exact UTF-8 paths (including tabs and newlines) are never line-split.
func rawPaths(raw []byte, roots []string) (map[string]struct{}, error) {
	if len(raw) > maxOutput {
		return nil, errUnavailable
	}
	out := map[string]struct{}{}
	if len(raw) == 0 {
		return out, nil
	}
	if raw[len(raw)-1] != 0 {
		return nil, errUnavailable
	}
	rows := bytes.Split(raw[:len(raw)-1], []byte{0})
	if len(rows)%2 != 0 || len(rows)/2 > maxPaths {
		return nil, errUnavailable
	}
	for i := 0; i < len(rows); i += 2 {
		f := strings.Split(string(rows[i]), " ")
		if len(f) != 5 || len(f[0]) != 7 || f[0][0] != ':' || !mode(f[0][1:]) || !mode(f[1]) || !oid(f[2]) || !oid(f[3]) || len(f[4]) != 1 || !strings.Contains("ADMT", f[4]) {
			return nil, errUnavailable
		}
		p := string(rows[i+1])
		if !validPath(p) {
			return nil, errUnavailable
		}
		if _, ok := out[p]; ok {
			return nil, errUnavailable
		}
		// Endpoint-union roots, not a receipt of changed submodules.
		if f[0][1:] == "160000" || f[1] == "160000" || excluded(p, roots) {
			continue
		}
		out[p] = struct{}{}
	}
	return out, nil
}

type treeEntry struct {
	path    string
	gitlink bool
}

func treePaths(raw []byte) ([]treeEntry, error) {
	if len(raw) > maxOutput {
		return nil, errUnavailable
	}
	if len(raw) == 0 {
		return nil, nil
	}
	if raw[len(raw)-1] != 0 {
		return nil, errUnavailable
	}
	rows := bytes.Split(raw[:len(raw)-1], []byte{0})
	if len(rows) > maxEntries {
		return nil, errUnavailable
	}
	out := make([]treeEntry, 0, len(rows))
	seen := map[string]bool{}
	for _, r := range rows {
		a, p, ok := bytes.Cut(r, []byte{'\t'})
		f := strings.Split(string(a), " ")
		if !ok || len(f) != 3 || !mode(f[0]) || f[0] == "000000" || !oid(f[2]) || !validPath(string(p)) || seen[string(p)] {
			return nil, errUnavailable
		}
		if (f[0] == "160000" && f[1] != "commit") || (f[0] != "160000" && f[1] != "blob") {
			return nil, errUnavailable
		}
		if attributePath(string(p)) {
			return nil, errUnavailable
		}
		seen[string(p)] = true
		out = append(out, treeEntry{string(p), f[0] == "160000"})
	}
	return out, nil
}
func canonicalUint(raw []byte) (uint64, error) {
	if len(raw) == 0 || len(raw) > 20 || len(raw) > 1 && raw[0] == '0' {
		return 0, errUnavailable
	}
	for _, c := range raw {
		if c < '0' || c > '9' {
			return 0, errUnavailable
		}
	}
	n, e := strconv.ParseUint(string(raw), 10, 64)
	if e != nil {
		return 0, errUnavailable
	}
	return n, nil
}
