//go:build darwin || linux

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitTellsApartWhyBBDidNotConfirmTheThread(t *testing.T) {
	const missing = `echo '{"ok":false,"error":{"code":"thread_not_found","message":"` + privateBBText + `"}}'; exit 1`
	const broken = `echo '{"ok":false,"error":{"code":"error","message":"` + privateBBText + `"}}'; echo '` + privateBBText + `' >&2; exit 1`
	for name, c := range map[string]struct{ script, want string }{
		"interpreter missing": {"#!/usr/bin/env looptender-example-missing-program\n", "the bb program could not run (bb exit code 127), so thr_example01 was not checked"},
		"cannot be started":   {"#!/nonexistent/example-interpreter\n", "the bb program could not run, so thr_example01 was not checked"},
		"no such thread":      {"#!/bin/sh\n" + missing + "\n", "BB has no thread thr_example01"},
		"stopped":             {"#!/bin/sh\nkill -9 $$\n", "bb did not answer, so thr_example01 was not checked"},
		"another failure":     {"#!/bin/sh\n" + broken + "\n", "BB could not confirm thread thr_example01 (bb exit code 1)"},
		"unusable answer":     {"#!/bin/sh\necho '" + privateBBText + "'\n", "BB could not confirm thread thr_example01 (bb exit code 0)"},
	} {
		t.Run(name, func(t *testing.T) {
			onTerminal(t, true)
			lookup := initThreadProvider
			threadLookup(t, "", nil)
			f := newSetupFixture(t)
			cli := filepath.Join(t.TempDir(), "bb")
			if err := os.WriteFile(cli, []byte(c.script), 0o700); err != nil {
				t.Fatal(err)
			}
			initThreadProvider = func(ctx context.Context, _ func(string) (string, error), thread string) (string, error) {
				return lookup(ctx, func(string) (string, error) { return cli, nil }, thread)
			}
			code, out, errOut := f.typed(t, f.shortArgs(), "example-thread-loop", "Fictional task.", "bb", "thr_example01", "claude-code", "example-thread-loop")
			if code != 0 || !strings.Contains(out, c.want) {
				t.Fatalf("%d, want %q:\n%s\n%s", code, c.want, out, errOut)
			}
			if strings.Contains(out+errOut, privateBBText) {
				t.Fatalf("printed bb's own text:\n%s\n%s", out, errOut)
			}
		})
	}
}
