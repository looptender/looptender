//go:build !windows

package testkill

import (
	"io"
	"os"
)

const Code = -1

func Process(p *os.Process) error { return p.Kill() }

func ConnectionEnded(err error) bool { return err == io.EOF }
