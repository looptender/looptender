package winbatch

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func Quote(cmd *exec.Cmd) {
	if cmd.Err != nil || cmd.Path == "" {
		return
	}
	path, err := started(cmd)
	if err != nil {
		return
	}
	switch strings.ToLower(filepath.Ext(strings.TrimRight(path, " ."))) {
	case ".bat", ".cmd":
	default:
		return
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		cmd.Err = fmt.Errorf("cmd.exe cannot be found: %w", err)
		return
	}
	shell := filepath.Join(system, "cmd.exe")
	var args []string
	if len(cmd.Args) > 1 {
		args = cmd.Args[1:]
	}
	line, err := commandLine(shell, path, args)
	if err != nil {
		cmd.Err = err
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.Path, cmd.SysProcAttr.CmdLine = shell, line
}

func started(cmd *exec.Cmd) (string, error) {
	path := cmd.Path
	if cmd.Dir != "" && filepath.VolumeName(path) == "" && !os.IsPathSeparator(path[0]) {
		path = filepath.Join(cmd.Dir, path)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return exec.LookPath(path)
}
