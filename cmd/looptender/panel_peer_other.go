//go:build !darwin && !linux && !windows

package main

import (
	"errors"
	"net"
)

type systemPeerProcess struct{}

func peerPID(net.Conn) (int, bool) { return 0, false }

func (systemPeerProcess) parent(int) (int, int, error)  { return 0, 0, errors.New("unsupported") }
func (systemPeerProcess) environ(int) ([]string, error) { return nil, errors.New("unsupported") }
