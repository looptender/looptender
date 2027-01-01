package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/looptender/looptender/internal/snapshot"
)

var promptExecutable = keepgoingExecutable

const (
	prefixInstalled  = "installed"
	prefixOtherBuild = "other_build"
	prefixMissing    = "missing"
	prefixUnknown    = "unknown"
	prefixNotProgram = "not_program"
	prefixUnverified = "unverified"
)

func promptPrefixProgram(prefix string) (string, bool) {
	p := strings.TrimSpace(prefix)
	p = strings.TrimPrefix(p, "& ")
	if len(p) >= 2 && p[0] == '\'' && p[len(p)-1] == '\'' {
		inner := p[1 : len(p)-1]
		if runtime.GOOS == "windows" {
			inner = strings.ReplaceAll(inner, "''", "'")
		} else {
			inner = strings.ReplaceAll(inner, `'\''`, "'")
		}
		return inner, inner != "" && !strings.Contains(inner, "\x00")
	}
	if p == "" || strings.ContainsAny(p, " \t\n'\"$`;&|<>(){}*?") {
		return "", false
	}
	return p, true
}

func checkPromptPrefix(prefix string) (verdict, program string) {
	program, ok := promptPrefixProgram(prefix)
	if !ok {
		return prefixUnknown, ""
	}
	verdict, _ = checkProgramPath(program)
	if verdict == prefixNotProgram {
		verdict = prefixMissing
	}
	return verdict, program
}

type hashBudget struct{ files int }

const hashFileLimit = 64 << 20

func checkProgramPath(program string) (verdict, resolved string) {
	return checkProgramWith(program, &hashBudget{files: 1})
}

func checkProgramWith(program string, b *hashBudget) (verdict, resolved string) {
	path := program
	if !strings.ContainsRune(path, os.PathSeparator) {
		found, err := exec.LookPath(path)
		if err != nil {
			return prefixMissing, ""
		}
		path = found
	}
	info, err := os.Stat(path)
	if err == nil && info.IsDir() {
		return prefixNotProgram, ""
	}
	if err != nil || !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0) {
		return prefixMissing, ""
	}
	resolved = realPath(path)
	self, err := os.Stat(realPath(promptExecutable()))
	if err != nil {
		return prefixUnknown, resolved
	}
	switch {
	case os.SameFile(info, self):
		return prefixInstalled, resolved
	case info.Size() != self.Size():
		return prefixOtherBuild, resolved
	case b.files <= 0 || info.Size() > hashFileLimit:
		return prefixUnverified, resolved
	}
	b.files--
	if sameFileBytes(path, realPath(promptExecutable())) {
		return prefixInstalled, resolved
	}
	return prefixOtherBuild, resolved
}

func sameFileBytes(a, b string) bool {
	da, errA := fileDigest(a)
	db, errB := fileDigest(b)
	return errA == nil && errB == nil && da == db
}

func fileDigest(path string) (string, error) {
	f, err := snapshot.OpenRegular(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, hashFileLimit+1)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

func promptRefreshPrefix() string {
	prefix := commandQuote(promptExecutable())
	if runtime.GOOS == "windows" {
		prefix = "& " + prefix
	}
	return prefix
}
