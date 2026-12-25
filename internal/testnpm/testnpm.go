package testnpm

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

const standIn = "__npm-stand-in"

func init() {
	if len(os.Args) > 2 && os.Args[1] == standIn {
		os.Exit(run(os.Args[2], os.Args[3:]))
	}
}

type Call struct {
	Args   []string
	Stdin  string
	Folder string
	Files  map[string]string
}

type Program struct {
	Path   string
	folder string
}

func Install(t testing.TB, folder, name, reply string, readStdin bool) Program {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	p := Program{Path: filepath.Join(folder, name), folder: folder}
	script := "#!/bin/sh\nexec '" + self + "' " + standIn + " \"$(dirname \"$0\")\" \"$@\"\n"
	if runtime.GOOS == "windows" {
		p.Path += ".cmd"
		script = "@ECHO off\r\nSETLOCAL\r\n\"" + self + "\" " + standIn + " \"%~dp0.\" %*\r\n"
	}
	files := map[string]string{p.Path: script, filepath.Join(folder, "reply"): reply}
	if readStdin {
		files[filepath.Join(folder, "read-stdin")] = ""
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func (p Program) Hang(t testing.TB, d time.Duration) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(p.folder, "hang"), []byte(d.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (p Program) Calls(t testing.TB) []Call {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(p.folder, "call-*"))
	if err != nil {
		t.Fatal(err)
	}
	var calls []Call
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var c Call
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, c)
	}
	return calls
}

func run(folder string, args []string) int {
	call := Call{Args: args, Files: map[string]string{}}
	call.Folder, _ = os.Getwd()
	for _, arg := range args {
		if !filepath.IsAbs(arg) {
			continue
		}
		if content, err := os.ReadFile(arg); err == nil {
			call.Files[arg] = string(content)
		}
	}
	if _, err := os.Stat(filepath.Join(folder, "read-stdin")); err == nil {
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			return 3
		}
		call.Stdin = string(b)
	}
	raw, err := json.Marshal(call)
	if err != nil {
		return 3
	}
	name := time.Now().UTC().Format("20060102T150405.000000000")
	if err := os.WriteFile(filepath.Join(folder, "new-"+name), raw, 0o600); err != nil {
		return 3
	}
	if err := os.Rename(filepath.Join(folder, "new-"+name), filepath.Join(folder, "call-"+name)); err != nil {
		return 3
	}
	if raw, err := os.ReadFile(filepath.Join(folder, "hang")); err == nil {
		d, err := time.ParseDuration(string(raw))
		if err != nil {
			return 3
		}
		time.Sleep(d)
	}
	reply, err := os.ReadFile(filepath.Join(folder, "reply"))
	if err != nil {
		return 3
	}
	if _, err := os.Stdout.Write(reply); err != nil {
		return 3
	}
	return 0
}
