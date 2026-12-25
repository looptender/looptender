//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/creack/pty"
)

func TestCortexInitOfferIsPackApply(t *testing.T) {
	const agents, answers = "# Example\n\nKeep this.", "n\ny\n\n\n\ny\n"
	root, file := packOfferFixture(t, agents, true, answers)
	offered, errs := runPackInit(t, context.Background(), root)
	want := packText(t, agents, "no-code-comments")
	packWant(t, file, want)

	other, otherFile := packFixture(t, agents)
	packAnswers(t, true, answers)
	code, applied, applyErrs := runPack(t, "apply", "--project", other)
	if code != exitOK || !strings.HasSuffix(offered, applied) || errs != applyErrs {
		t.Fatalf("the offer differs from pack apply:\n%s\n%s", offered, applied)
	}
	packWant(t, otherFile, want)
}

func TestCortexInitOfferByEnterAloneWritesNothing(t *testing.T) {
	root, file := packOfferFixture(t, "", true, strings.Repeat("\n", 20))
	runPackInit(t, context.Background(), root)
	packWant(t, file, "")
}

func TestCortexInitReportsARefusedWrite(t *testing.T) {
	root, file := packOfferFixture(t, "# Example\n", true, "")
	answers, changed := strings.NewReader("\n\n\n\n\ny\n"), false
	cortexPackStdin = packReaderFunc(func(b []byte) (int, error) {
		if !changed {
			changed = true
			if err := os.WriteFile(file, []byte("# Newer\n"), 0o644); err != nil {
				t.Error(err)
			}
		}
		return answers.Read(b)
	})
	if out, errs := runPackInit(t, context.Background(), root); !strings.Contains(errs, "file_changed") || !strings.Contains(out, "did not finish") {
		t.Fatalf("%s %s", out, errs)
	}
	packWant(t, file, "# Newer\n")
}

func TestCortexInitOfferNeedsATerminalOnBothSides(t *testing.T) {
	master, slave, err := pty.Open()
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	defer master.Close()
	defer slave.Close()
	file, err := os.Create(filepath.Join(t.TempDir(), "captured"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	packAnswers(t, true, "")
	if !cortexPackOfferTTY(slave) || cortexPackOfferTTY(file) || cortexPackOfferTTY(&bytes.Buffer{}) {
		t.Fatal("the offer does not follow the output")
	}
	packAnswers(t, false, "")
	if cortexPackOfferTTY(slave) {
		t.Fatal("the offer does not follow the input")
	}
}
