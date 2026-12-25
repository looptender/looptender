package snapshottest

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const marker = ".present"

func Files(t testing.TB, dir string) []string {
	t.Helper()
	names, err := files(runtime.GOOS, dir)
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func files(goos, dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if goos != "windows" {
		return names, nil
	}
	var out []string
	for _, name := range names {
		if record, ok := strings.CutSuffix(name, marker); ok && slices.Contains(names, record) {
			info, err := os.Lstat(filepath.Join(dir, name))
			if err != nil {
				return nil, err
			}
			if info.Mode().IsRegular() && info.Size() == 0 {
				continue
			}
		}
		out = append(out, name)
	}
	return out, nil
}
