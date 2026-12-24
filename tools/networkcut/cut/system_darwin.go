package cut

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const commandTimeout = 10 * time.Second

var machinePattern = regexp.MustCompile(`"IOPlatformUUID" = "([0-9A-Fa-f-]{36})"`)

type host struct{}

func Host() System { return host{} }

func (host) Virtual() (bool, error) {
	present, err := syscall.SysctlUint32("kern.hv_vmm_present")
	if err != nil {
		return false, err
	}
	model, err := syscall.Sysctl("hw.model")
	if err != nil {
		return false, err
	}
	return isVirtual(present, model), nil
}

func isVirtual(present uint32, model string) bool {
	return present == 1 && strings.HasPrefix(model, "VirtualMac")
}

func (h host) MachineID() (string, error) {
	out, _, err := h.Run("/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice")
	if err != nil {
		return "", err
	}
	m := machinePattern.FindStringSubmatch(out)
	if m == nil {
		return "", errors.New("this machine reports no hardware identifier")
	}
	return m[1], nil
}

func (host) Superuser() bool { return os.Geteuid() == 0 }

func (host) RootOwned(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s is not a file only root can write", path)
	}
	return nil
}

func (host) Run(name string, args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LANG=C"}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func (host) CopySelf(to string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	b, err := os.ReadFile(self)
	if err != nil {
		return err
	}
	if err := os.Remove(to); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.WriteFile(to, b, 0o700)
}

func (host) Now() time.Time        { return time.Now() }
func (host) Sleep(d time.Duration) { time.Sleep(d) }
