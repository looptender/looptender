package runner

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

var ErrProgramSearchUnfinished = errors.New("a folder on the search path could not be searched")

func FindProgram(name, searchPath string) (string, error) {
	for _, dir := range filepath.SplitList(searchPath) {
		if !filepath.IsAbs(dir) {
			continue
		}
		candidate := filepath.Join(dir, name)
		if found, err := exec.LookPath(candidate); err == nil {
			return found, nil
		}
		if _, err := os.Stat(candidate); err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return "", ErrProgramSearchUnfinished
		}
	}
	return "", nil
}

func ProgramSHA256(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("the program is not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	start := make([]byte, 2)
	_, err = io.ReadFull(f, start)
	f.Close()
	if err != nil {
		return "", err
	}
	if string(start) == "#!" {
		return "", errors.New("the program is a script, so its hash would not identify what it runs")
	}
	return fileSHA256(path)
}
