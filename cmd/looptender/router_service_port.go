//go:build darwin || linux

package main

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var (
	routerPortWait  = 10 * time.Second
	routerPortPause = 100 * time.Millisecond
)

func loopbackPortFree(port int) bool {
	return loopbackPortOpens(port) || runtime.GOOS == "darwin" && loopbackPortRefuses(port)
}

func loopbackPortRefuses(port int) bool {
	c, err := net.DialTimeout("tcp4", "127.0.0.1:"+strconv.Itoa(port), time.Second)
	if err == nil {
		_ = c.Close()
	}
	return errors.Is(err, syscall.ECONNREFUSED)
}

func loopbackPortOpens(port int) bool {
	ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

func (rec routerServiceRecord) socketLabel() string {
	if rec.Backend != "systemd" || !rec.HeldPort {
		return ""
	}
	return routerSocketLabel(rec)
}

func routerSocketLabel(rec routerServiceRecord) string {
	return strings.TrimSuffix(rec.FrontLabel, ".service") + ".socket"
}

func (rec routerServiceRecord) socketDefinition() string {
	return filepath.Join(filepath.Dir(rec.FrontDefinition), routerSocketLabel(rec))
}

func routerSocketDefinition(rec routerServiceRecord) []byte {
	if rec.socketLabel() == "" {
		return nil
	}
	return []byte("[Unit]\nDescription=looptender account router port\n\n[Socket]\nListenStream=127.0.0.1:" + strconv.Itoa(rec.Port) +
		"\nTriggerLimitIntervalSec=0\n\n[Install]\nWantedBy=sockets.target\n")
}

func routerSocketRegistration(ctx context.Context, h routerServiceHost, rec routerServiceRecord) string {
	return routerServiceRegistration(ctx, h, rec, routerSocketLabel(rec), rec.socketDefinition())
}

func routerInstallPortProblem(ctx context.Context, h routerServiceHost, want routerServiceRecord) string {
	if want.Port <= 0 || h.portFree == nil || h.portFree(want.Port) {
		return ""
	}
	rec, recorded, err := readRouterServiceRecord(want.Dir)
	ours := err == nil && recorded && rec.Port == want.Port && validateRouterServiceRecord(h, want.Dir, rec) == nil &&
		routerServiceRegistration(ctx, h, rec, rec.FrontLabel, rec.FrontDefinition) != serviceAbsent
	return routerPortProblem(ctx, want.Dir, rec, ours, want)
}

func routerPortComesFree(ctx context.Context, h routerServiceHost, rec routerServiceRecord) bool {
	if !rec.HeldPort || h.portFree == nil {
		return true
	}
	for deadline := time.Now().Add(routerPortWait); !h.portFree(rec.Port); {
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(routerPortPause):
		}
	}
	return true
}
