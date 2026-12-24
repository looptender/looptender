package main

import (
	"os"

	"github.com/looptender/looptender/internal/snapshot"
)

func openCortexRegistry(path string) (*os.File, error) {
	return snapshot.Open(path)
}
