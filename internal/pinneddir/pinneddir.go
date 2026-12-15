package pinneddir

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
)

var (
	ErrUnavailable = errors.New("the folder or file cannot be used safely")
	ErrNotExist    = errors.New("not found")
)

func components(path string) ([]string, error) {
	if path == "" || !filepath.IsAbs(path) {
		return nil, ErrUnavailable
	}
	clean := filepath.Clean(path)
	if clean != path && clean+string(filepath.Separator) != path {
		return nil, ErrUnavailable
	}
	rest := strings.TrimPrefix(clean, filepath.VolumeName(clean))
	var out []string
	for _, c := range strings.Split(rest, string(filepath.Separator)) {
		if c == "" {
			continue
		}
		if c == "." || c == ".." {
			return nil, ErrUnavailable
		}
		out = append(out, c)
	}
	return out, nil
}

func tempName(name string) (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "." + name + "-" + hex.EncodeToString(b), nil
}

func validName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\`)
}
