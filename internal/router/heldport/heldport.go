//go:build unix

package heldport

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"syscall"
)

const Name = "Front"

var ErrNone = errors.New("the service manager handed over no socket")

func Listen(port int) (net.Listener, error) {
	fds, err := activate(Name)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNone, err)
	}
	return adopt(fds, port)
}

func adopt(fds []int, port int) (net.Listener, error) {
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("%d is not a port", port)
	}
	files := make([]*os.File, len(fds))
	for i, fd := range fds {
		syscall.CloseOnExec(fd)
		files[i] = os.NewFile(uintptr(fd), "held port")
		defer files[i].Close()
	}
	if len(fds) == 0 {
		return nil, ErrNone
	}
	if len(fds) != 1 {
		return nil, fmt.Errorf("the service manager handed over %d sockets, not one", len(fds))
	}
	if !listening(fds[0]) {
		return nil, errors.New("what the service manager handed over is not a listening socket")
	}
	ln, err := net.FileListener(files[0])
	if err != nil {
		return nil, errors.New("what the service manager handed over is not a listening socket")
	}
	want := netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), uint16(port))
	if got, ok := ln.Addr().(*net.TCPAddr); !ok || got.AddrPort() != want {
		err := fmt.Errorf("the service manager handed over a socket on %s, not on %s", ln.Addr(), want)
		ln.Close()
		return nil, err
	}
	return ln, nil
}
