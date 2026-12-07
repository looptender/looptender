package runner

import (
	"encoding/binary"
	"syscall"
	"time"
)

func bootTime() (time.Time, bool) {
	raw, err := syscall.Sysctl("kern.boottime")
	if err != nil || len(raw) < 8 {
		return time.Time{}, false
	}
	sec := int64(binary.LittleEndian.Uint64([]byte(raw[:8])))
	return time.Unix(sec, 0), sec > 0
}
