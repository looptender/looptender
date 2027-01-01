//go:build windows

package sessionpipe

import (
	"fmt"
	"os"
	"syscall"

	"github.com/looptender/looptender/internal/snapshot"
)

func openEvents(path string) (*os.File, error) { return snapshot.Open(path) }

func fileIdentity(f *os.File, _ os.FileInfo) string {
	var d syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &d); err != nil {
		return ""
	}
	return fmt.Sprintf("windows:%d:%d:%d", d.VolumeSerialNumber, d.FileIndexHigh, d.FileIndexLow)
}

func othersCanWrite(string, os.FileInfo) (refused bool, known bool) { return false, false }
