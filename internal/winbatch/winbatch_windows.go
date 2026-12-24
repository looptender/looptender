package winbatch

import (
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func Quote(cmd *exec.Cmd) {
	switch strings.ToLower(filepath.Ext(cmd.Path)) {
	case ".bat", ".cmd":
	default:
		return
	}
	line := `""` + cmd.Path + `"`
	for _, arg := range cmd.Args[1:] {
		line += " " + syscall.EscapeArg(arg)
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CmdLine = line + `"`
}
