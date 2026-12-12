//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestInitOnARealTerminalRefusesAnOldScriptTypedAhead(t *testing.T) {
	threadLookup(t, "claude-code", nil)
	for name, script := range map[string][]string{
		"bb thread with a takeover yes": {"example-loop", "PROJECT", "", "Fictional task, done when checked.", "yes", "bb", "thr_example01", "claude-code", "", "", "", "yes", "", "", "", "", "", "", "", "", "", ""},
		"headless with a yes":           {"first-loop", "PROJECT", "", "Fictional task.", "yes", "codex", "", "", "", "", "", "", "", "", "", "", "yes"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSetupFixture(t)
			master, slave, err := pty.Open()
			if err != nil {
				t.Skipf("no pseudo-terminal: %v", err)
			}
			defer master.Close()
			defer slave.Close()
			go func() { _, _ = io.Copy(io.Discard, master) }()
			input := strings.ReplaceAll(lines(script...), "PROJECT", f.project)
			if _, err := master.Write([]byte(input)); err != nil {
				t.Fatal(err)
			}
			var out, errOut bytes.Buffer
			done := make(chan int, 1)
			go func() {
				done <- setupLoop(env{context.Background(), &out, &errOut}, f.shortArgs(), slave, f.lookPath)
			}()
			var code int
			select {
			case code = <-done:
			case <-time.After(30 * time.Second):
				master.Close()
				<-done
				t.Fatalf("setup waited for more input after the script:\n%s", out.String())
			}
			if code == 0 || !strings.Contains(errOut.String(), "more input was already waiting") {
				t.Fatalf("%d %s %s", code, out.String(), errOut.String())
			}
			wroteNothing(t, f)
		})
	}
}

func TestInitOnARealTerminalDropsANameTypedBeforeTheConfirmation(t *testing.T) {
	f := newSetupFixture(t)
	master, slave, err := pty.Open()
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	defer master.Close()
	defer slave.Close()
	go func() { _, _ = io.Copy(io.Discard, master) }()
	if _, err := master.Write([]byte(lines("example-loop", "Fictional task, done when checked.", "2", "example-loop"))); err != nil {
		t.Fatal(err)
	}
	var out, errOut lockedBuffer
	done := make(chan int, 1)
	go func() {
		done <- setupLoop(env{context.Background(), &out, &errOut}, f.shortArgs(), slave, f.lookPath)
	}()
	deadline := time.Now().Add(30 * time.Second)
	for !strings.Contains(out.String(), "To create this setup") {
		if time.Now().After(deadline) {
			t.Fatalf("no confirmation:\n%s\n%s", out.String(), errOut.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	select {
	case code := <-done:
		t.Fatalf("the typed-ahead name answered the confirmation: %d\n%s", code, out.String())
	default:
	}
	wroteNothing(t, f)
	if _, err := master.Write([]byte("example-loop\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("%d %s %s", code, out.String(), errOut.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the name typed at the prompt was not read")
	}
}
