package remote

import (
	"sync"
	"time"
)

const (
	auditRepeatWindow   = time.Minute
	auditRepeatMax      = 64
	auditSeveralActions = "several"
	auditOutcomeRefused = "refused"
)

type refusalKind struct {
	device, key, login, reason string
}

type refusalRepeats struct {
	started      time.Time
	count        int
	severalLoops bool
	action, loop string
	stop         func()
}

type auditRepeats struct {
	mu     sync.Mutex
	write  func(AuditEntry) bool
	now    func() time.Time
	after  func(time.Duration, func()) func()
	kinds  map[refusalKind]*refusalRepeats
	closed bool
}

func afterFunc(d time.Duration, f func()) func() {
	t := time.AfterFunc(d, f)
	return func() { t.Stop() }
}

func newAuditRepeats(now func() time.Time, write func(AuditEntry) bool) *auditRepeats {
	return &auditRepeats{write: write, now: now, after: afterFunc, kinds: map[refusalKind]*refusalRepeats{}}
}

func (a *auditRepeats) record(e AuditEntry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	kind := refusalKind{device: e.Device, key: e.Key, login: e.Login, reason: e.Reason}
	refused := e.Outcome == auditOutcomeRefused && !a.closed
	if g := a.kinds[kind]; refused && g != nil {
		if a.now().Sub(g.started) < auditRepeatWindow {
			g.add(e)
			return
		}
		a.end(kind, g)
	}
	for k, g := range a.kinds {
		if k.login == e.Login {
			a.flush(k, g)
		}
	}
	e.Time = a.now()
	if !a.write(e) || !refused {
		return
	}
	if len(a.kinds) >= auditRepeatMax {
		a.endOldest()
	}
	g := &refusalRepeats{started: e.Time}
	a.kinds[kind] = g
	g.stop = a.after(auditRepeatWindow, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.kinds[kind] == g {
			a.end(kind, g)
		}
	})
}

func (g *refusalRepeats) add(e AuditEntry) {
	if g.count == 0 {
		g.action, g.loop, g.severalLoops = e.Action, e.Loop, false
	}
	if g.action != e.Action {
		g.action = auditSeveralActions
	}
	if g.severalLoops || g.loop != e.Loop {
		g.loop, g.severalLoops = "", true
	}
	g.count++
}

func (a *auditRepeats) flush(kind refusalKind, g *refusalRepeats) {
	if g.count == 0 {
		return
	}
	a.write(AuditEntry{Time: a.now(), Device: kind.device, Key: kind.key, Login: kind.login, Action: g.action, Loop: g.loop, Outcome: auditOutcomeRefused, Reason: kind.reason, Repeated: g.count})
	g.count = 0
}

func (a *auditRepeats) end(kind refusalKind, g *refusalRepeats) {
	g.stop()
	a.flush(kind, g)
	delete(a.kinds, kind)
}

func (a *auditRepeats) endOldest() {
	var kind refusalKind
	var oldest *refusalRepeats
	for k, g := range a.kinds {
		if oldest == nil || g.started.Before(oldest.started) {
			kind, oldest = k, g
		}
	}
	a.end(kind, oldest)
}

func (a *auditRepeats) close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	for k, g := range a.kinds {
		a.end(k, g)
	}
}
