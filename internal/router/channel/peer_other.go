//go:build unix && !linux && !darwin

package channel

import "net"

func systemPeerUID(*net.UnixConn) (int, bool) { return 0, false }
