//go:build !windows

package proctree

import "os/exec"

type Tree struct{}

func Start(cmd *exec.Cmd) (*Tree, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &Tree{}, nil
}

func (*Tree) Close() {}
