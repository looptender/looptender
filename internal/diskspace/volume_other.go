//go:build !unix

package diskspace

import "path/filepath"

func VolumeID(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	if v := filepath.VolumeName(abs); v != "" {
		return "vol:" + v
	}
	return ""
}
