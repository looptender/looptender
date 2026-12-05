//go:build !darwin && !linux

package main

import (
	"errors"
	"net"
)

type systemPeerProcess struct{}

// Without peer credentials every opening counts as an agent's for the
// local claim grant.
func peerPID(net.Conn) (int, bool) { return 0, false }

func (systemPeerProcess) parent(int) (int, int, error)  { return 0, 0, errors.New("unsupported") }
func (systemPeerProcess) environ(int) ([]string, error) { return nil, errors.New("unsupported") }
