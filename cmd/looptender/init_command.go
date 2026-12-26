package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/looptender/looptender/internal/snapshot"
)

type initShell struct {
	windows    bool
	home       string
	executable string
	lookPath   func(string) (string, error)
}

func currentShell(lookPath func(string) (string, error)) initShell {
	home, _ := os.UserHomeDir()
	return initShell{windows: runtime.GOOS == "windows", home: home, executable: keepgoingExecutable(), lookPath: lookPath}
}

func (s initShell) command(cfgPath string, words ...string) string {
	return strings.Join(append(append([]string{s.program()}, words...), "-c", s.path(cfgPath)), " ")
}

func (s initShell) program() string {
	const name = "looptender"
	if found, err := s.lookPath(name); err == nil && filepath.IsAbs(found) && sameProgram(found, s.executable) {
		return name
	}
	if s.windows {
		return "& " + commandQuote(s.executable)
	}
	return s.path(s.executable)
}

func sameProgram(a, b string) bool {
	x, err1 := snapshot.Stat(a)
	y, err2 := snapshot.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(x, y)
}

func (s initShell) path(p string) string {
	const plain = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-+@"
	if s.windows || !strings.HasPrefix(p, "/") || strings.Trim(p, plain+" ") != "" {
		return commandQuote(p)
	}
	if home := strings.TrimSuffix(s.home, "/"); strings.HasPrefix(home, "/") && strings.HasPrefix(p, home+"/") {
		p = "~" + strings.TrimPrefix(p, home)
	}
	return strings.ReplaceAll(p, " ", `\ `)
}

func printInitStep(w io.Writer, what string, commands ...string) {
	fmt.Fprintf(w, "%s\n\n", what)
	for _, c := range commands {
		fmt.Fprintf(w, "  %s\n", c)
	}
	fmt.Fprintln(w)
}
