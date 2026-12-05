package main

import (
	"net"
	"os"
	"strings"
)

// The panel's private socket learns who opened a session from the system,
// not from the client's JSON: the peer process ID of the connection, then
// that process's environment and the environments of its same-user
// ancestors. A BB thread identity or a loop supervisor marker anywhere in
// that chain marks the opening as an agent's, and so does any process in the
// chain that cannot be read. An agent cannot simply omit it: unsetting a
// variable in a child leaves it in the parent. It stays cooperative evidence:
// a process that re-parents itself away from its agent (a double fork that
// lets its parent exit) leaves the chain. So can a same-user agent that
// redeems a person's 30-second opening code (an address or launch page in
// the panel's private directory) before the person's browser does: it gets
// a person session. Neither gets a grant, because the grant also needs the
// operating system's presence check, which only a person can pass.
//
// Today only the local claim grant consults it. Other person-only panel
// actions still use the client-declared caller.

const peerAncestorLimit = 64

// peerProcess reads one process: its parent, its user and its environment.
type peerProcess interface {
	parent(pid int) (ppid, uid int, err error)
	environ(pid int) ([]string, error)
}

// panelPeerAgent says whether the process at the other end of c, or an
// ancestor of it that runs as this user, carries an agent identity; true too
// when that cannot be established.
var panelPeerAgent = func(c net.Conn) bool {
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
			// Another user's process (login, launchd, sshd) ends this
			// user's chain.
			return false
		}
		env, err := p.environ(pid)
		if err != nil {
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
