//go:build darwin || linux

package main

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func systemdStarts(t *testing.T, unit []byte) []string {
	t.Helper()
	line := regexp.MustCompile(`(?m)^ExecStart=(.*)$`).FindSubmatch(unit)
	if line == nil {
		t.Fatalf("no command in %s", unit)
	}
	var args []string
	for _, word := range regexp.MustCompile(`"((?:[^"\\]|\\.)*)"`).FindAllSubmatch(line[1], -1) {
		args = append(args, strings.NewReplacer(`\\`, `\`, `\"`, `"`, `%%`, `%`).Replace(string(word[1])))
	}
	path, plain := strings.CutPrefix(args[0], ":")
	if !plain {
		t.Errorf("systemd would replace variables in %q", args)
	}
	args[0] = path
	return args
}

func TestSystemdStartsTheRouterWithItsOwnArguments(t *testing.T) {
	h, dir, _, _, _ := makeFakeRouterServiceHost(t, "linux")
	rec, err := newRouterServiceRecord(h, dir, filepath.Join(filepath.Dir(dir), `100% "$HOME" accounts`), 43123, "https://provider.example.com", true)
	if err != nil {
		t.Fatal(err)
	}
	core, front, err := routerServiceDefinitions(h, rec)
	if err != nil {
		t.Fatal(err)
	}
	wantCore, wantFront := routerServiceArgs(rec)
	if got := systemdStarts(t, core); !slices.Equal(got, wantCore) {
		t.Errorf("router: systemd starts %q, want %q", got, wantCore)
	}
	if got := systemdStarts(t, front); !slices.Equal(got, wantFront) {
		t.Errorf("front: systemd starts %q, want %q", got, wantFront)
	}
}
