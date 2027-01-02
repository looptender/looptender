//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWakeSetupRequiresFreshTerminalAnswers(t *testing.T) {
	for _, answer := range []string{"yes", "no"} {
		t.Run(answer, func(t *testing.T) {
			s := newStandInSinks(t)
			p := startOnPTY(t, func(f setupFixture) []string {
				program, _ := f.lookPath("sessionpipe")
				if err := os.MkdirAll(filepath.Dir(program), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(s.program, program); err != nil {
					t.Fatal(err)
				}
				return []string{"--agent", "sessionpipe", "--name", "orchard", "--directory", f.destination, "--session", spSession, "--wake-when-idle", "--task", "Check the orchard", "--max-sends", "3"}
			})
			p.waitFor("Events file sessionpipe will write", 1)
			p.typeLines("", "no")
			p.waitFor("Write this setup?", 1)
			p.typeLines("yes", "yes")
			p.waitFor("Run it now?", 1)
			p.typeLines(answer)
			if code := p.exit(); code != exitOK {
				t.Fatal(p.errOut.String())
			}
			if _, adds := s.calls(); (len(adds) == 1) != (answer == "yes") || len(adds) > 1 {
				t.Fatalf("answer %s, adds %v", answer, adds)
			}
		})
	}
}
