package daemoninfo

import (
	"bufio"
	"context"
	"fmt"
	"github.com/looptender/looptender/internal/lock"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestLeaseOwnedProcess(t *testing.T) {
	if dir := os.Getenv("LOOPTENDER_FICTIONAL_LEASE_CHILD"); dir != "" {
		l, err := lock.AcquireNamed(dir, lock.Daemon)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Release()
		s, err := StartWithLease(dir, "example-child", false, l.DiagnosticLease())
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		fmt.Println("example-ready")
		var b [1]byte
		_, _ = io.ReadFull(os.Stdin, b[:])
		return
	}
	dir := t.TempDir()
	e, err := lock.OpenEvidence(dir, true)
	if err != nil {
		t.Skip("native diagnostic identity unsupported")
	}
	e.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestLeaseOwnedProcess$")
	c.Env = append(os.Environ(), "LOOPTENDER_FICTIONAL_LEASE_CHILD="+dir, "GORACE=atexit_sleep_ms=0")
	in, err := c.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	defer func() {
		if !waited {
			c.Process.Kill()
			c.Wait()
		}
	}()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "example-ready\n" {
		t.Fatal(line, err)
	}
	if _, err := QueryLease(ctx, dir); err != nil {
		t.Fatal(err)
	}
	// Abruptly end only this owned child; stale locator cannot authenticate after exit.
	c.Process.Kill()
	c.Wait()
	waited = true
	if _, err := QueryLease(ctx, dir); err == nil {
		t.Fatal("crashed process still supplied proof")
	}
	next, err := lock.AcquireNamed(dir, lock.Daemon)
	if err != nil {
		t.Fatal("OS exclusion not released", err)
	}
	defer next.Release()
	if _, err := QueryLease(ctx, dir); err == nil {
		t.Fatal("new acquisition accepted crashed locator")
	}
}
