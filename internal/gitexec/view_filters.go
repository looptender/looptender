package gitexec

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	maxNamesBytes        = 200 << 10
	maxNamesBytesWindows = 20 << 10
)

func filterNames(listing string) map[string]bool {
	names := map[string]bool{}
	for _, entry := range strings.Split(listing, "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		name, filter := strings.CutPrefix(key, "filter.")
		name, clean := strings.CutSuffix(name, ".clean")
		name, process := strings.CutSuffix(name, ".process")
		if filter && (clean || process) && value != "" {
			names[name] = true
		}
	}
	return names
}

func (v *View) settleFiltered(filters map[string]bool, read Reader) error {
	if len(filters) == 0 || v.copied.IsZero() {
		return nil
	}
	run := func(in *View, args ...string) (string, error) {
		return read(in, append([]string{"-C", v.tree}, args...)...)
	}
	out, err := run(v, "diff", "--ignore-submodules=all", "--no-renames", "--no-ext-diff", "--no-textconv", "--diff-filter=M", "--name-only", "-z")
	if err != nil {
		return err
	}
	changed := wholeNames(out)
	if len(changed) == 0 {
		return nil
	}
	if changed, err = v.unmoved(changed, run); err != nil {
		return err
	}
	var filtered []string
	for _, names := range nameGroups(changed) {
		out, err := run(v, append([]string{"check-attr", "-z", "filter", "--"}, names...)...)
		if err != nil {
			return err
		}
		fields := wholeNames(out)
		for i := 0; i+2 < len(fields); i += 3 {
			if filters[fields[i+2]] {
				filtered = append(filtered, fields[i])
			}
		}
	}
	if len(filtered) == 0 {
		return nil
	}
	v.kept = ""
	for _, names := range nameGroups(filtered) {
		if _, err := run(v, append([]string{"update-index", "--assume-unchanged", "--"}, names...)...); err != nil {
			return err
		}
	}
	return nil
}

func (v *View) unmoved(changed []string, run Reader) ([]string, error) {
	const name = "index.compare"
	if _, err := v.copy(v.index, name, maxIndexBytes); err != nil {
		return nil, err
	}
	later := *v
	later.compare = filepath.Join(v.folder, name)
	at := time.Now().Add(viewAbandoned)
	if err := os.Chtimes(later.compare, at, at); err != nil {
		return nil, err
	}
	out, err := run(&later, "diff-files", "--ignore-submodules=all", "--name-only", "-z")
	if err != nil {
		return nil, err
	}
	moved := map[string]bool{}
	for _, name := range wholeNames(out) {
		moved[name] = true
	}
	var same []string
	for _, name := range changed {
		if !moved[name] {
			same = append(same, name)
		}
	}
	return same, nil
}

func wholeNames(out string) []string {
	end := strings.LastIndex(out, "\x00")
	if end < 0 {
		return nil
	}
	return strings.Split(out[:end], "\x00")
}

func nameGroups(names []string) [][]string {
	limit := maxNamesBytes
	if runtime.GOOS == "windows" {
		limit = maxNamesBytesWindows
	}
	var groups [][]string
	size := 0
	for _, name := range names {
		if size += len(name) + 3; len(groups) == 0 || size > limit {
			groups, size = append(groups, nil), len(name)+3
		}
		groups[len(groups)-1] = append(groups[len(groups)-1], name)
	}
	return groups
}
