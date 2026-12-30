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

	routerPortHeldWait = 3 * time.Second
)

const (
	portHeldByManager = "service_manager"
	portHeldByFront   = "front"
	portHeldByOther   = "other_program"
	portHeldByNobody  = "nobody"
	portHeldUnknown   = "unknown"

	routerServicesStopped = "; both services are stopped; run the same command again in a minute"
)

func routerSocketState(ctx context.Context, h routerServiceHost, rec routerServiceRecord) systemdState {
	return inspectSystemd(ctx, serviceHost{platform: h.platform, query: h.query}, servicePlan{Backend: "systemd", Label: routerSocketLabel(rec), Definition: rec.socketDefinition()})
}

func routerPortHolder(ctx context.Context, h routerServiceHost, rec routerServiceRecord, own, handedOver bool) string {
	if !rec.HeldPort {
		if own {
			return portHeldByFront
		}
		return ""
	}
	socket := systemdState{}
	if rec.Backend == "systemd" {
		if socket = routerSocketState(ctx, h, rec); socket.registration == "loaded" && socket.active == "active" {
			return portHeldByManager
		}
	}
	switch {
	case loopbackPortRefuses(rec.Port):
		return portHeldByNobody
	case own && !handedOver:
		return portHeldByFront
	case own && rec.Backend == "launchd":
		return portHeldByManager
	case !own && (socket.registration == "loaded" || socket.registration == "absent") && (socket.active == "inactive" || socket.active == "failed"):
		return portHeldByOther
	}
	return portHeldUnknown
}

func routerPortAfterInstall(ctx context.Context, h routerServiceHost, rec routerServiceRecord) string {
	if !rec.HeldPort || h.portFree == nil {
		return ""
	}
	for deadline := time.Now().Add(routerPortHeldWait); ; {
		holder := routerPortHolder(ctx, h, rec, false, false)
		if holder == portHeldByManager {
			return holder
		}
		if holder == portHeldUnknown && rec.Backend == "launchd" {
			return ""
		}
		if ctx.Err() != nil {
			return portHeldUnknown
		}
		if time.Now().After(deadline) {
			return holder
		}
		select {
		case <-ctx.Done():
		case <-time.After(routerPortPause):
		}
	}
}

func loopbackPortFree(port int) bool {
	if runtime.GOOS == "darwin" {
		return loopbackPortRefuses(port)
	}
	return loopbackPortOpens(port)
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
	if !recorded {
		if left := routerSocketLeft(ctx, h, want); left != "" {
			return left
		}
	}
	return routerPortProblem(ctx, want.Dir, rec, ours, want)
}

func routerSocketLeft(ctx context.Context, h routerServiceHost, rec routerServiceRecord) string {
	if h.backend() != "systemd" || routerSocketRegistration(ctx, h, rec) != "loaded" {
		return ""
	}
	return "systemd still has the socket unit " + routerSocketLabel(rec) + " of a router service that was removed by an earlier looptender, and holds its port with nobody serving it. Run this yourself, in Terminal: looptender router service remove --dir " + shellQuote(rec.Dir)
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
