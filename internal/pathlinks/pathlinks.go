package pathlinks

import (
	"os"
	"path/filepath"
	"strings"
)

const maxLinks = 64

func Locations(path string) []string {
	sep := string(filepath.Separator)
	root := func(p string) (string, []string) {
		volume := filepath.VolumeName(p)
		return volume + sep, strings.Split(filepath.ToSlash(p[len(volume):]), "/")
	}
	at, rest := root(path)
	var out []string
	links := 0
	for len(rest) > 0 {
		name := rest[0]
		rest = rest[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			at = filepath.Dir(at)
			continue
		}
		next := filepath.Join(at, name)
		info, err := os.Lstat(next)
		if err != nil {
			return append(out, filepath.Join(append([]string{next}, rest...)...))
		}
		if info.Mode()&os.ModeSymlink == 0 {
			at = next
			continue
		}
		out = append(out, next)
		target, err := os.Readlink(next)
		if links++; err != nil || links > maxLinks {
			return out
		}
		if filepath.IsAbs(target) {
			var parts []string
			at, parts = root(target)
			rest = append(parts, rest...)
		} else {
			rest = append(strings.Split(filepath.ToSlash(target), "/"), rest...)
		}
	}
	return append(out, at)
}
