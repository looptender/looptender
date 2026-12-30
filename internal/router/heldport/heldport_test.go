//go:build unix

package heldport

import (
	"errors"
	"net"
	"strings"
	"syscall"
	"testing"
)

func handOver(t *testing.T, c interface {
	SyscallConn() (syscall.RawConn, error)
}) int {
	t.Helper()
	raw, err := c.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	fd := -1
	if err := raw.Control(func(from uintptr) { fd, err = syscall.Dup(int(from)) }); err != nil || fd < 0 {
		t.Fatal(err)
	}
	return fd
}

func listen(t *testing.T, network, address string) *net.TCPListener {
	t.Helper()
	ln, err := net.Listen(network, address)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln.(*net.TCPListener)
}

func TestAHandedOverSocketAnswersAndStaysHeld(t *testing.T) {
	held := listen(t, "tcp4", "127.0.0.1:0")
	port := held.Addr().(*net.TCPAddr).Port
	for range 2 {
		ln, err := adopt([]int{handOver(t, held)}, port)
		if err != nil {
			t.Fatal(err)
		}
		waiting, err := net.Dial("tcp4", held.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		if c, err := ln.Accept(); err != nil {
			t.Fatal(err)
		} else {
			c.Close()
		}
		waiting.Close()
		ln.Close()
		if other, err := net.Listen("tcp4", held.Addr().String()); err == nil {
			other.Close()
			t.Fatal("the port was free after the front let go of its socket")
		}
	}
}

func TestOnlyTheFrontsOwnSocketIsTaken(t *testing.T) {
	own := listen(t, "tcp4", "127.0.0.1:0")
	port := own.Addr().(*net.TCPAddr).Port
	client, err := net.Dial("tcp4", own.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	everywhere := listen(t, "tcp4", "0.0.0.0:0")
	silent, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Bind(silent, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	name, err := syscall.Getsockname(silent)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := syscall.Dup(silent)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(kept)
	for name, c := range map[string]struct {
		fds  []int
		port int
		says string
	}{
		"none":              {nil, port, "no socket"},
		"two":               {[]int{handOver(t, own), handOver(t, own)}, port, "2 sockets"},
		"another port":      {[]int{handOver(t, own)}, port + 1, "not on 127.0.0.1:"},
		"every address":     {[]int{handOver(t, everywhere)}, everywhere.Addr().(*net.TCPAddr).Port, "handed over a socket on 0.0.0.0:"},
		"not listening":     {[]int{silent}, name.(*syscall.SockaddrInet4).Port, "not a listening socket"},
		"no port":           {[]int{handOver(t, own)}, 0, "0 is not a port"},
		"a wrapped port":    {[]int{handOver(t, own)}, port + 65536, "is not a port"},
		"a connection":      {[]int{handOver(t, client.(*net.TCPConn))}, port, "not a listening socket"},
		"a datagram socket": {[]int{handOver(t, udp.(*net.UDPConn))}, port, "not a listening socket"},
	} {
		if ln, err := adopt(c.fds, c.port); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v %v", name, ln, err)
		}
	}
	if listening(kept) {
		t.Error("the refused socket was made to listen")
	}
	if ln, err := Listen(port); ln != nil || !errors.Is(err, ErrNone) {
		t.Errorf("outside a service: %v %v", ln, err)
	}
}
