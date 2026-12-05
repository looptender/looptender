package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net"

	"golang.org/x/sys/unix"
)

type systemPeerProcess struct{}

func peerPID(c net.Conn) (int, bool) {
	u, ok := c.(*net.UnixConn)
	if !ok {
		return 0, false
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return 0, false
	}
	pid, found := 0, false
	_ = raw.Control(func(fd uintptr) {
		if v, err := unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID); err == nil && v > 0 {
			pid, found = v, true
		}
	})
	return pid, found
}

func (systemPeerProcess) parent(pid int) (int, int, error) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(k.Proc.P_pid) != pid {
		return 0, 0, errors.New("process unavailable")
	}
	return int(k.Eproc.Ppid), int(k.Eproc.Ucred.Uid), nil
}

func (systemPeerProcess) environ(pid int) ([]string, error) {
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return nil, err
	}
	return parseProcargs2(raw)
}

// parseProcargs2 reads KERN_PROCARGS2: argc, the executable path, padding,
// argc arguments, then the environment up to an empty string.
func parseProcargs2(raw []byte) ([]string, error) {
	if len(raw) < 4 {
		return nil, errors.New("short procargs")
	}
	argc := int(binary.LittleEndian.Uint32(raw[:4]))
	rest := raw[4:]
	i := bytes.IndexByte(rest, 0)
	if i < 0 {
		return nil, errors.New("no executable path")
	}
	rest = rest[i:]
	for len(rest) > 0 && rest[0] == 0 {
		rest = rest[1:]
	}
	var env []string
	for n := 0; len(rest) > 0; n++ {
		j := bytes.IndexByte(rest, 0)
		if j < 0 {
			j = len(rest)
		}
		s := string(rest[:j])
		if j < len(rest) {
			rest = rest[j+1:]
		} else {
			rest = nil
		}
		if n < argc {
			continue
		}
		if s == "" {
			break
		}
		env = append(env, s)
	}
	return env, nil
}
