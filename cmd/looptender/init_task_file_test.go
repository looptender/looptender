package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

func TestInitTaskFileAdmissionAndStoredBytes(t *testing.T) {
	exactUTF8 := " " + strings.Repeat("界", (initTaskLimit-4)/3) + "\n\t "
	if len(exactUTF8) != initTaskLimit {
		t.Fatal("bad boundary fixture")
	}
	for _, tc := range []struct {
		name, text string
		accept     bool
	}{
		{"ascii exact", strings.Repeat("x", initTaskLimit), true},
		{"utf8 exact", exactUTF8, true},
		{"framing", " \r\nfictional 界🙂\n  indentation\n\t ", true},
		{"ascii overflow", strings.Repeat("x", initTaskLimit+1), false},
		{"utf8 overflow whitespace", exactUTF8 + " ", false},
		{"invalid utf8", "fictional-private-task\xff", false},
		{"blank", " \r\n\t ", false},
	} {
		for _, goal := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/goal=%t", tc.name, goal), func(t *testing.T) {
				f := newSetupFixture(t)
				p := filepath.Join(f.root, "private-input.md")
				if e := os.WriteFile(p, []byte(tc.text), 0600); e != nil {
					t.Fatal(e)
				}
				args := append(f.args(), "--task", "", "--task-file", p, fmt.Sprintf("--with-goal=%t", goal), "--json")
				for _, preview := range []bool{true, false} {
					call := append([]string{}, args...)
					if preview {
						call = append(call, "--dry-run")
					}
					code, out, errOut := f.run(t, call, "")
					if (code == exitOK) != tc.accept {
						t.Fatalf("accept=%t exit=%d err=%s", tc.accept, code, errOut)
					}
					if !tc.accept {
						if out != "" || strings.Contains(errOut, "fictional-private-task") || strings.Contains(errOut, p) {
							t.Fatal("refusal exposed input/path or reported success")
						}
					}
					if preview || !tc.accept {
						if _, e := os.Stat(f.destination); !os.IsNotExist(e) {
							t.Fatal("refusal/preview created destination")
						}
					}
				}
				after, e := os.ReadFile(p)
				if e != nil || !bytes.Equal(after, []byte(tc.text)) {
					t.Fatal("input changed")
				}
				if tc.accept {
					assertInitTaskBytes(t, f, tc.text, goal)
					cfg, e := config.Load(filepath.Join(f.destination, config.FileName))
					if e != nil {
						t.Fatal(e)
					}
					gate, e := control.Load(cfg.Loop.StateDir)
					if e != nil || gate.Enabled {
						t.Fatal("fixture setup enabled supervision")
					}
				}
			})
		}
	}
}

func TestInitTaskFileRegularTargetPolicy(t *testing.T) {
	for _, kind := range []string{"directory", "regular link", "directory link", "missing"} {
		for _, goal := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/goal=%t", kind, goal), func(t *testing.T) {
				f := newSetupFixture(t)
				p := filepath.Join(f.root, "input")
				task := " \nFictional task 界\n\t "
				switch kind {
				case "directory":
					if e := os.Mkdir(p, 0700); e != nil {
						t.Fatal(e)
					}
				case "regular link", "directory link":
					target := f.project
					if kind == "regular link" {
						target = filepath.Join(f.root, "regular.md")
						if e := os.WriteFile(target, []byte(task), 0600); e != nil {
							t.Fatal(e)
						}
					}
					if e := os.Symlink(target, p); e != nil {
						if runtime.GOOS == "windows" {
							t.Skipf("symlink fixture unavailable: %v", e)
						}
						t.Fatal(e)
					}
				}
				code, _, errOut := f.run(t, append(f.args(), "--task", "", "--task-file", p, fmt.Sprintf("--with-goal=%t", goal)), "")
				if kind == "regular link" {
					if code != exitOK {
						t.Fatalf("regular link refused: %s", errOut)
					}
					assertInitTaskBytes(t, f, task, goal)
				} else {
					if code == exitOK {
						t.Fatal("nonregular or missing input accepted")
					}
					if _, e := os.Stat(f.destination); !os.IsNotExist(e) {
						t.Fatal("refusal created destination")
					}
					if strings.Contains(errOut, p) {
						t.Fatal("path-bearing acquisition error exposed")
					}
				}
			})
		}
	}
}
