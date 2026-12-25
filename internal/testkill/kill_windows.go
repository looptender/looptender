package testkill

import (
	"errors"
	"io"
	"os"

	"golang.org/x/sys/windows"
)

const Code = 0x6b696c6c

const waitForEnd = 10_000

func Process(p *os.Process) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(p.Pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if err := windows.TerminateProcess(h, Code); err != nil {
		return err
	}
	if p.Pid == os.Getpid() {
		return nil
	}
	event, err := windows.WaitForSingleObject(h, waitForEnd)
	if err == nil && event != windows.WAIT_OBJECT_0 {
		err = errors.New("testkill: the process is still running")
	}
	return err
}

func ConnectionEnded(err error) bool {
	return err == io.EOF || errors.Is(err, windows.WSAECONNRESET)
}
