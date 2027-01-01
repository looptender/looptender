//go:build !unix

package config

import (
	"os"

	snapfile "github.com/looptender/looptender/internal/snapshot"
)

func openRoutesFile(path string) (*os.File, error) { return snapfile.OpenRegular(path) }

func ownedByUser(os.FileInfo) bool { return true }

func privateMode(os.FileInfo) bool { return true }
