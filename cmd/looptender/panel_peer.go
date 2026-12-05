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
// chain that cannot be read, unless another user's process started it. An
// agent cannot simply omit it: unsetting a variable in a child leaves it in
// the parent. It stays cooperative evidence:
// a process that re-parents itself away from its agent (a double fork that
// lets its parent exit) leaves the chain.
//
// On a panel a person started, every action that grants or restores
// authority, or changes builds, routes, accounts or allowances, needs a
// session opened this way (personOpened in panel_changes.go). Pause, stop
// and rejecting a request stay open to any session.

const peerAncestorLimit = 64

// peerProcess reads one process: its parent, its user and its environment.
type peerProcess interface {
	parent(pid int) (ppid, uid int, err error)
	environ(pid int) ([]string, error)
}

// panelPeerAgent says whether the process at the other end of c, or an
// ancestor of it that runs as this user, carries an agent identity; true too
// when that cannot be established.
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
			// Another user's process (login, launchd, sshd) ends this
			// user's chain.
			return false
		}
		env, err := p.environ(pid)
		if err != nil {
			// A process of this user whose environment cannot be read ends
			// the chain only when another user's process started it: the
			// privilege-separated session process of a Linux sshd switches
			// to the user without exec, so the kernel hides its environment,
			// and its parent is the root monitor. Started by this user's own
			// process, it counts as an agent's.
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
