package session

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestWindowsProcessLiveness(t *testing.T) {
	if !alive(os.Getpid()) {
		t.Fatal("this process is reported gone")
	}
	const systemProcess = 4
	if !alive(systemProcess) {
		t.Fatal("a process this user may not open is reported gone")
	}
	cmd := exec.Command(os.Args[0], "-test.run", "^$")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	kept, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(kept)
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if alive(cmd.Process.Pid) {
		t.Fatal("an ended process with an open handle is reported running")
	}
}

func TestWindowsUnknownClaimIsBelieved(t *testing.T) {
	dir := t.TempDir()
	id := Identity{Kind: "bb", ID: "thr_example_one"}
	c, err := Take(dir, id, Holder{Loop: "example-loop", PID: os.Getpid(), Until: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(c.holder)
	if err != nil {
		t.Fatal(err)
	}
	c.Release()
	if err := os.WriteFile(c.holder, b, 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(filepath.Join(dir, id.Key()+".lock"))
	if err != nil {
		t.Fatal(err)
	}
	unshared, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	unknown := Peek(dir, id)
	if err := windows.CloseHandle(unshared); err != nil {
		t.Fatal(err)
	}
	if unknown == nil {
		t.Fatal("a claim that could not be examined was reported free")
	}
	if h := Peek(dir, id); h != nil {
		t.Fatalf("believed %+v once the claim could be examined", h)
	}
}
