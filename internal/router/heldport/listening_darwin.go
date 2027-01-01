//go:build darwin

package heldport

import "golang.org/x/sys/unix"

const tcpStateListen = 1

func listening(fd int) bool {
	info, err := unix.GetsockoptTCPConnectionInfo(fd, unix.IPPROTO_TCP, unix.TCP_CONNECTION_INFO)
	return err == nil && info.State == tcpStateListen
}
