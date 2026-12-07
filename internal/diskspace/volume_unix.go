//go:build unix

package diskspace

import (
	"os"
	"strconv"
	"syscall"
)

func VolumeID(dir string) string {
	info, err := os.Stat(dir)
	if err != nil {
		return ""
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return "dev:" + strconv.FormatUint(uint64(st.Dev), 10)
}
