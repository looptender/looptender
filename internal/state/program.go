package state

import (
	"os"
	"path/filepath"
	"runtime"
)

func SafeDir(dir string) bool { return safeSearchDir(dir) }

func SafeProgram(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !safeSearchDir(filepath.Dir(path)) {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil || !safeSearchDir(filepath.Dir(real)) {
		return false
	}
	info, err := os.Stat(real)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode().Perm()&0o100 != 0 && info.Mode().Perm()&0o022 == 0 && ownedByUser(info, true)
}
