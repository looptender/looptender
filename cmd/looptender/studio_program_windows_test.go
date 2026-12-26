package main

import (
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestStudioProgramOnWindows(t *testing.T) {
	isolateTestUserDir(t, t.TempDir())
	root := t.TempDir()
	directory := dockScratch(t, root, time.Now().UTC())
	program := filepath.Join(t.TempDir(), "looptender.exe")
	if out, err := exec.Command("go", "build", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	before := treeDigest(t, root)
	out, errs := &dockBuffer{}, &dockBuffer{}
	cmd := exec.Command(program, "studio", "--read-only", "--offline", "--no-open", "--directory", directory)
	cmd.Stdout, cmd.Stderr = out, errs
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	var address string
	for deadline := time.Now().Add(60 * time.Second); address == ""; time.Sleep(20 * time.Millisecond) {
		select {
		case err := <-exited:
			t.Fatalf("the program did not start Studio: %v\n%s", err, errs.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("no address printed:\n%s\n%s", out.String(), errs.String())
		}
		address = studioTerminalOpening.FindString(out.String())
	}
	checkStudioTerminal(t, address, "")
	if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(cmd.Process.Pid)); err != nil {
		t.Fatalf("console event: %v", err)
	}
	select {
	case err := <-exited:
		if err != nil || errs.String() != "" {
			t.Fatalf("the program did not stop cleanly: %v\n%s", err, errs.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the program did not stop")
	}
	host := strings.TrimPrefix(address[:strings.Index(address, "/open/")], "http://")
	if c, err := net.DialTimeout("tcp4", host, 2*time.Second); err == nil {
		c.Close()
		t.Fatal("something still answers on Studio's port")
	}
	if treeDigest(t, root) != before {
		t.Fatal("reading Studio changed the registry or a loop's files")
	}
}
