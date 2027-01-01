//go:build unix

package runner

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func spawn(argv []string, workdir, dir string, env []string, acp string) (int, error) {
	cmd, err := wrapperCommand(argv, workdir, dir, env, acp)
	if err != nil {
		return 0, err
	}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	observeSpawnForTest(cmd.Process, workdir)
	go cmd.Wait()
	return pid, nil
}

func alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func turnProcessesGone(pid int) bool {
	return pid > 0 && errors.Is(syscall.Kill(-pid, 0), syscall.ESRCH)
}

func ownedTerminator() (func() error, error) {
	pid := os.Getpid()
	group, err := syscall.Getpgid(0)
	if err != nil || group != pid {
		return nil, errors.New("runner: wrapper does not own its process group")
	}
	return func() error { return syscall.Kill(-pid, syscall.SIGTERM) }, nil
}

func configureWrapper(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
