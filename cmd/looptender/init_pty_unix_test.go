//go:build darwin || linux

package main

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

type ptySetup struct {
	t      *testing.T
	f      setupFixture
	master *os.File
	out    *lockedBuffer
	errOut *lockedBuffer
	done   chan int
}

func startOnPTY(t *testing.T, args func(setupFixture) []string) *ptySetup {
	t.Helper()
	f := newSetupFixture(t)
	master, slave, err := pty.Open()
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	t.Cleanup(func() { master.Close(); slave.Close() })
	go func() { _, _ = io.Copy(io.Discard, master) }()
	s := &ptySetup{t: t, f: f, master: master, out: &lockedBuffer{}, errOut: &lockedBuffer{}, done: make(chan int, 1)}
	a := f.shortArgs()
	if args != nil {
		a = args(f)
	}
	go func() {
		s.done <- setupLoop(env{context.Background(), s.out, s.errOut}, a, slave, f.lookPath)
	}()
	return s
}

func (s *ptySetup) typeLines(lines ...string) {
	s.t.Helper()
	if _, err := s.master.Write([]byte(strings.Join(lines, "\n") + "\n")); err != nil {
		s.t.Fatal(err)
	}
}

func (s *ptySetup) waitFor(prompt string, count int) {
	s.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for strings.Count(s.out.String(), prompt) < count {
		select {
		case code := <-s.done:
			s.t.Fatalf("setup ended (%d) before %q:\n%s\n%s", code, prompt, s.out.String(), s.errOut.String())
		default:
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("no %q:\n%s", prompt, s.out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (s *ptySetup) exit() int {
	s.t.Helper()
	select {
	case code := <-s.done:
		return code
	case <-time.After(30 * time.Second):
		s.master.Close()
		<-s.done
		s.t.Fatalf("setup waited for more input:\n%s", s.out.String())
		return 0
	}
}

func TestInitOnARealTerminalRefusesAnOldScriptTypedAhead(t *testing.T) {
	threadLookup(t, "claude-code", nil)
	for name, script := range map[string][]string{
		"bb thread with a takeover yes": {"example-loop", "PROJECT", "", "Fictional task, done when checked.", "yes", "bb", "thr_example01", "claude-code", "", "", "", "yes", "", "", "", "", "", "", "", "", "", ""},
		"headless with a yes":           {"first-loop", "PROJECT", "", "Fictional task.", "yes", "codex", "", "", "", "", "", "", "", "", "", "", "yes"},
	} {
		t.Run(name, func(t *testing.T) {
			s := startOnPTY(t, nil)
			for i := range script {
				script[i] = strings.ReplaceAll(script[i], "PROJECT", s.f.project)
			}
			s.typeLines(script...)
			if code := s.exit(); code == 0 || !strings.Contains(s.errOut.String(), "no setup written") {
				t.Fatalf("%d %s %s", code, s.out.String(), s.errOut.String())
			}
			wroteNothing(t, s.f)
		})
	}
}

func TestInitOnARealTerminalDropsANameTypedBeforeTheConfirmation(t *testing.T) {
	s := startOnPTY(t, nil)
	s.waitFor("Loop name", 1)
	s.typeLines("example-loop")
	s.waitFor("how will you know it is done?", 1)
	s.typeLines("Fictional task, done when checked.")
	s.waitFor("Agent (number or name)", 1)
	s.typeLines("2", "yes")
	s.waitFor("Give the agent these permissions?", 1)
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(s.out.String(), "To create this setup") {
		t.Fatalf("a typed-ahead yes gave the permissions:\n%s", s.out.String())
	}
	s.typeLines("no", "example-loop")
	s.waitFor("To create this setup", 1)
	time.Sleep(300 * time.Millisecond)
	select {
	case code := <-s.done:
		t.Fatalf("the typed-ahead name answered the confirmation: %d\n%s", code, s.out.String())
	default:
	}
	wroteNothing(t, s.f)
	s.typeLines("example-loop")
	if code := s.exit(); code != 0 {
		t.Fatalf("%d %s %s", code, s.out.String(), s.errOut.String())
	}
}

func TestInitOnARealTerminalStopsWhenMoreInputArrivesWithTheTask(t *testing.T) {
	for name, rest := range map[string][]string{
		"a task pasted as two lines":      {"Add a fictional README.", "Done when it is committed."},
		"answers typed ahead of the task": {"Add a fictional README. Done when it is committed.", "2", "example-loop"},
	} {
		t.Run(name, func(t *testing.T) {
			s := startOnPTY(t, nil)
			s.waitFor("Loop name", 1)
			s.typeLines("example-loop")
			s.waitFor("how will you know it is done?", 1)
			s.typeLines(rest...)
			errOut := s.errOut.String
			if code := s.exit(); code == 0 || !strings.Contains(errOut(), "more input arrived with the task: either the task was pasted as more than one line, or later answers were typed ahead") || strings.Contains(errOut(), "the task arrived as more than one line") {
				t.Fatalf("%d %s %s", code, s.out.String(), errOut())
			}
			wroteNothing(t, s.f)
		})
	}
}

func withoutPendingQuery(t *testing.T, flushToo bool) {
	t.Helper()
	pending, flush := initTTYPending, initTTYFlush
	if flushToo {
		initTTYPending = ttyPendingUnsupported
	}
	initTTYFlush = ttyFlushUnsupported
	t.Cleanup(func() { initTTYPending, initTTYFlush = pending, flush })
}

func TestInitWithoutAPendingInputQueryWritesNothing(t *testing.T) {
	withoutPendingQuery(t, true)
	for name, script := range map[string][]string{
		"every answer and the name typed ahead": {"example-loop", "Fictional task, done when checked.", "2", "example-loop"},
		"a blank name, then the rest ahead":     {"", "Fictional task, done when checked.", "2", "project"},
		"a refused agent, then more lines":      {"example-loop", "Fictional task.", "yes", "claude", "example-loop"},
	} {
		t.Run(name, func(t *testing.T) {
			s := startOnPTY(t, nil)
			s.typeLines(script...)
			if code := s.exit(); code == 0 || !strings.Contains(s.errOut.String(), "cannot report input that was typed or pasted ahead") || !strings.Contains(s.errOut.String(), "--advanced") {
				t.Fatalf("%d %s %s", code, s.out.String(), s.errOut.String())
			}
			if strings.Contains(s.out.String(), "Loop name") {
				t.Fatalf("asked questions it could not confirm:\n%s", s.out.String())
			}
			wroteNothing(t, s.f)
		})
	}
}

func TestInitWithoutAFlushRefusesTheConfirmation(t *testing.T) {
	withoutPendingQuery(t, false)
	s := startOnPTY(t, nil)
	s.waitFor("Loop name", 1)
	s.typeLines("example-loop")
	s.waitFor("how will you know it is done?", 1)
	s.typeLines("Fictional task, done when checked.")
	s.waitFor("Agent (number or name)", 1)
	s.typeLines("2")
	if code := s.exit(); code == 0 || !strings.Contains(s.errOut.String(), "cannot report input that was typed or pasted ahead") || strings.Contains(s.out.String(), "To create this setup") {
		t.Fatalf("%d %s %s", code, s.out.String(), s.errOut.String())
	}
	wroteNothing(t, s.f)
}

func TestInitAdvancedWithoutAPendingQueryStopsAtARefusedAnswer(t *testing.T) {
	withoutPendingQuery(t, true)
	s := startOnPTY(t, func(f setupFixture) []string { return append(f.shortArgs(), "--advanced") })
	s.waitFor("Loop name", 1)
	s.typeLines("Example Loop")
	if code := s.exit(); code == 0 || !strings.Contains(s.errOut.String(), "this terminal cannot report whether more input is waiting, so setup stops at a refused answer") || strings.Contains(s.errOut.String(), "more input was already waiting") || !strings.Contains(s.errOut.String(), "--non-interactive") {
		t.Fatalf("%d %s %s", code, s.out.String(), s.errOut.String())
	}
	wroteNothing(t, s.f)
}
