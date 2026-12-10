package main

import (
	"net"
	"os"
	"strings"
)

const peerAncestorLimit = 64

type peerProcess interface {
	parent(pid int) (ppid, uid int, err error)
	environ(pid int) ([]string, error)
}

var panelPeerAgent = systemPanelPeerAgent

func systemPanelPeerAgent(c net.Conn) bool {
	pid, ok := peerPID(c)
	if !ok {
		return true
	}
	return peerChainAgent(systemPeerProcess{}, pid, os.Getuid())
}

func peerChainAgent(p peerProcess, pid, uid int) bool {
	for range peerAncestorLimit {
		if pid <= 1 {
			return false
		}
		ppid, owner, err := p.parent(pid)
		if err != nil {
			return true
		}
		if owner != uid {
			return false
		}
		env, err := p.environ(pid)
		if err != nil {
			if ppid > 1 {
				if _, parentOwner, perr := p.parent(ppid); perr == nil && parentOwner != uid {
					return false
				}
			}
			return true
		}
		for _, kv := range env {
			name, _, _ := strings.Cut(kv, "=")
			for _, marker := range completionMarkers {
				if name == marker {
					return true
				}
			}
		}
		pid = ppid
	}
	return true
}
