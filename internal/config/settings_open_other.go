//go:build !unix

package config

import "os"

func openSettingsFile(path string) (*os.File, error) {
	return os.Open(path)
}
