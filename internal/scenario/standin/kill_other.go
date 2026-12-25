//go:build !unix

package main

import (
	"os"

	"github.com/looptender/looptender/internal/testkill"
)

func killParent() {
	if p, err := os.FindProcess(os.Getppid()); err == nil {
		testkill.Process(p)
	}
}
