//go:build darwin || linux

package main

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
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
	var once sync.Once
	stop := func() {
		once.Do(func() {
			stopped.Store(true)
			_, _ = f.Write([]byte("\n"))
			<-done
			f.Close()
			os.RemoveAll(dir)
		})
	}
	return accountConnectPathFirst(env, dir), stop, true
}

func accountConnectPortListening(ctx context.Context, pid, port int) bool {
	if pid <= 0 || port <= 0 {
		return false
	}
	for i := 0; i < 10; i++ {
		if accountConnectPortListeningOnce(ctx, pid, port) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(200 * time.Millisecond):
		}
	}
	return false
}

func accountConnectPortListeningOnce(ctx context.Context, pid, port int) bool {
	for _, tool := range []string{"/usr/sbin/lsof", "/usr/bin/lsof"} {
		if st, err := os.Stat(tool); err != nil || !st.Mode().IsRegular() {
			continue
		}
		run, cancel := context.WithTimeout(ctx, 3*time.Second)
		cmd := exec.CommandContext(run, tool, "-a", "-p", strconv.Itoa(pid), "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-nP", "-Fn")
		cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
		out, _ := cmd.Output()
		cancel()
		return accountConnectLsofListens(string(out), port)
	}
	return false
}

func accountConnectLsofListens(out string, port int) bool {
	suffix := ":" + strconv.Itoa(port)
	for _, line := range strings.Split(out, "\n") {
		name, ok := strings.CutPrefix(line, "n")
		if !ok || !strings.HasSuffix(name, suffix) {
			continue
		}
		switch strings.TrimSuffix(name, suffix) {
		case "127.0.0.1", "[::1]", "localhost", "*":
			return true
		}
	}
	return false
}
