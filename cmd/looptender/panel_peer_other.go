//go:build !darwin && !linux

package main

import (
	"errors"
	"net"
)

type systemPeerProcess struct{}

// Without peer credentials every opening counts as an agent's, so a
// person-started panel there offers only the actions any caller may take.
func peerPID(net.Conn) (int, bool) { return 0, false }

func (systemPeerProcess) parent(int) (int, int, error)  { return 0, 0, errors.New("unsupported") }
func (systemPeerProcess) environ(int) ([]string, error) { return nil, errors.New("unsupported") }
