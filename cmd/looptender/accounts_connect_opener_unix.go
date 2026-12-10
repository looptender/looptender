//go:build darwin || linux

package main

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
)

func accountConnectOpener(env []string, found func(string)) ([]string, func(), bool) {
	dir, err := os.MkdirTemp("", "looptender-sign-in-")
	if err != nil {
		return env, func() {}, false
	}
	fail := func() ([]string, func(), bool) {
		os.RemoveAll(dir)
		return env, func() {}, false
	}
	if strings.ContainsAny(dir, "'\n\x00:") || os.Chmod(dir, 0700) != nil {
		return fail()
	}
	pipe := filepath.Join(dir, "address")
	if syscall.Mkfifo(pipe, 0600) != nil {
		return fail()
	}
	f, err := os.OpenFile(pipe, os.O_RDWR, 0)
	if err != nil {
		return fail()
	}
	script := "#!/bin/sh\nu=\nfor a do u=$a; done\nprintf '%s\\n' \"$u\" > '" + pipe + "'\n"
	for _, name := range []string{"open", "xdg-open"} {
		if os.WriteFile(filepath.Join(dir, name), []byte(script), 0700) != nil {
			f.Close()
			return fail()
		}
	}
	var stopped atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		r := bufio.NewReaderSize(f, 16<<10)
		for {
			line, err := r.ReadSlice('\n')
			if stopped.Load() {
				return
			}
			if errors.Is(err, bufio.ErrBufferFull) {
				for errors.Is(err, bufio.ErrBufferFull) {
					_, err = r.ReadSlice('\n')
				}
				if err != nil || stopped.Load() {
					return
				}
				continue
			}
			if err != nil {
				return
			}
			found(strings.TrimSuffix(string(line), "\n"))
		}
	}()
	stop := func() {
		stopped.Store(true)
		_, _ = f.Write([]byte("\n"))
		<-done
		f.Close()
		os.RemoveAll(dir)
	}
	return accountConnectPathFirst(env, dir), stop, true
}
