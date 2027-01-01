//go:build unix

package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/router/channel"
	"github.com/looptender/looptender/internal/router/front"
	"github.com/looptender/looptender/internal/router/pointer"
)

const (
	pointerCheckFileName = "pointer-check.json"
	pointerLockName      = "pointer"
	pointerCheckEvery    = 5 * time.Second
	pointerProbeLimit    = time.Second
	pointerSilentFor     = 30 * time.Second
	pointerSampleGap     = 2 * time.Minute
	pointerTickLimit     = 45 * time.Second

	frontSilent = "silent"
	frontOther  = "other"
	frontNoTLS  = "no_tls"
	frontNoKey  = "no_key"
)

var pointerClock = time.Now

type frontVerdict int

const (
	frontUnknown frontVerdict = iota
	frontAnswers
	frontNotAnswering
	frontHeldByOther
	frontOtherFolder
	frontUnidentified
	frontPlain
	frontUnproven
)

type frontTarget struct {
	url, trust string
}

type frontSilence struct {
	Since time.Time `json:"since"`
	Last  time.Time `json:"last"`
}

type pointerCheckFile struct {
	Silent map[string]frontSilence `json:"silent"`
}

type pointerCheckResult struct {
	Waiting  bool
	Direct   int
	Silent   []string
	Problems []string
	Foreign  []foreignFront
}

func (r *pointerCheckResult) add(t frontTarget, v frontVerdict) {
	p := frontProblem(t, v)
	switch {
	case p == "":
	case v == frontNotAnswering:
		r.Silent = append(r.Silent, p)
	default:
		r.Problems = append(r.Problems, p)
	}
}

type pointerChecker struct {
	now     func() time.Time
	probe   func(context.Context, frontTarget) frontVerdict
	observe bool
}

func newPointerChecker(observe bool) pointerChecker {
	return pointerChecker{now: pointerClock, probe: probeFront, observe: observe}
}

func entryTarget(e pointerEntry) frontTarget {
	base := e.Record.BaseURL
	if e.Record.Kind == pointer.KindCodex {
		base = strings.TrimSuffix(base, routerCodexPrefix)
	}
	return frontTarget{url: strings.TrimSuffix(base, "/"), trust: e.Record.TrustFile}
}

func (t frontTarget) key() string { return t.url + " " + t.trust }

func (t frontTarget) port() string {
	u, err := url.Parse(t.url)
	if err != nil {
		return ""
	}
	return u.Port()
}

func pointedTargets(ps *pointerStateFile) []frontTarget {
	seen := map[frontTarget]bool{}
	var out []frontTarget
	for _, e := range ps.Entries {
		if t := entryTarget(e); !e.Record.Unpointed && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key() < out[j].key() })
	return out
}

func (c pointerChecker) check(ctx context.Context, dir string) pointerCheckResult {
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return pointerCheckResult{}
	}
	if _, err := channel.CheckDirectory(dir); err != nil {
		return pointerCheckResult{}
	}
	ps, err := readPointerState(dir)
	if err != nil {
		return pointerCheckResult{Problems: []string{"the pointer state cannot be read, so nothing was changed"}}
	}
	targets := pointedTargets(ps)
	if len(targets) == 0 {
		return pointerCheckResult{}
	}
	if c.observe {
		out := pointerCheckResult{}
		for _, t := range targets {
			v := checkFront(ctx, dir, t, pointerProbeLimit)
			if problem, fix := foreignFrontAdvice(dir, t, v); problem != "" {
				out.Foreign = append(out.Foreign, foreignFront{problem, fix})
				continue
			}
			out.add(t, v)
		}
		if ctx.Err() != nil {
			return pointerCheckResult{}
		}
		return out
	}
	verdicts, failing := map[frontTarget]frontVerdict{}, false
	for _, t := range targets {
		verdicts[t] = c.probe(ctx, t)
		failing = failing || verdicts[t] != frontAnswers
	}
	if ctx.Err() != nil {
		return pointerCheckResult{}
	}
	if _, err := os.Lstat(filepath.Join(dir, pointerCheckFileName)); !failing && os.IsNotExist(err) {
		return pointerCheckResult{}
	}
	l, err := lock.AcquireNamed(dir, pointerLockName)
	if errors.Is(err, lock.ErrHeld) {
		return pointerCheckResult{Waiting: failing}
	}
	if err != nil {
		return pointerCheckResult{Problems: []string{"the router's directory cannot be locked, so nothing was changed"}}
	}
	defer l.Release()
	return c.settle(ctx, dir, verdicts)
}

func (c pointerChecker) settle(ctx context.Context, dir string, verdicts map[frontTarget]frontVerdict) pointerCheckResult {
	out := pointerCheckResult{}
	ps, err := readPointerState(dir)
	if err != nil {
		return pointerCheckResult{Problems: []string{"the pointer state cannot be read, so nothing was changed"}}
	}
	now := c.now().UTC()
	before := readPointerCheck(dir)
	after := pointerCheckFile{Silent: map[string]frontSilence{}}
	for _, t := range pointedTargets(ps) {
		v := verdicts[t]
		reason := ""
		switch v {
		case frontHeldByOther:
			reason = frontOther
		case frontPlain:
			reason = frontNoTLS
		case frontUnproven:
			reason = frontNoKey
		case frontNotAnswering:
			s, had := before.Silent[t.key()]
			if !had || now.Before(s.Last) || now.Sub(s.Last) > pointerSampleGap || s.Last.Before(s.Since) {
				s = frontSilence{Since: now}
			}
			s.Last = now
			after.Silent[t.key()] = s
			if now.Sub(s.Since) >= pointerSilentFor {
				reason = frontSilent
			}
		}
		out.add(t, v)
		if reason == "" {
			out.Waiting = out.Waiting || v == frontNotAnswering
			continue
		}
		if c.probe(ctx, t) != v {
			delete(after.Silent, t.key())
			out.Waiting = true
			continue
		}
		n, problems := directEntries(dir, ps, t, reason, now)
		out.Direct += n
		out.Problems = append(out.Problems, problems...)
	}
	if err := writePointerCheck(dir, after); err != nil {
		out.Problems = append(out.Problems, "the pointer check's own record could not be saved")
	}
	return out
}

func directEntries(dir string, ps *pointerStateFile, t frontTarget, reason string, now time.Time) (int, []string) {
	var problems []string
	done := 0
	for key, e := range ps.Entries {
		if e.Record.Unpointed || entryTarget(e) != t {
			continue
		}
		digest, had := ps.Clients.Digests[e.ClientID]
		back := func() {
			ps.Entries[key] = e
			if had {
				ps.Clients.Digests[e.ClientID] = digest
			} else {
				delete(ps.Clients.Digests, e.ClientID)
			}
		}
		next, written, err := pointer.DirectFile(e.Path, e.Record, &ps.Clients, e.ClientID)
		if err != nil {
			back()
			problems = append(problems, directProblem(e.Path, err))
			continue
		}
		direct := e
		direct.Record, direct.DirectAt, direct.DirectReason = next, &now, reason
		ps.Entries[key] = direct
		if err := writePrivateJSON(filepath.Join(dir, pointerStateFileName), ps); err != nil {
			back()
			if uerr := written.Undo(); uerr != nil {
				problems = append(problems, fmt.Sprintf("%s now sends its sessions direct to the provider, but that could not be recorded", e.Path))
			} else {
				problems = append(problems, fmt.Sprintf("the pointer state could not be saved, so %s was left as it was", e.Path))
			}
			continue
		}
		done++
	}
	return done, problems
}

func directProblem(path string, err error) string {
	switch {
	case errors.Is(err, pointer.ErrChanged):
		return path + " was changed since looptender pointed it at the router, so it was left as it is"
	case errors.Is(err, pointer.ErrSettings):
		return path + " cannot be read as settings, so it was left as it is"
	}
	return path + " could not be read or written safely, so it was left as it is"
}

func frontProblem(t frontTarget, v frontVerdict) string {
	switch v {
	case frontNotAnswering:
		return "the router's front is not answering on port " + t.port()
	case frontHeldByOther:
		return "port " + t.port() + " is held by another program, or serves a certificate that pointed sessions do not trust"
	case frontUnproven:
		return unprovenFront(t)
	case frontUnknown:
		return "whether the router's front answers on port " + t.port() + " could not be checked from here, so nothing was changed"
	}
	return ""
}

func readPointerCheck(dir string) pointerCheckFile {
	var out pointerCheckFile
	b, err := os.ReadFile(filepath.Join(dir, pointerCheckFileName))
	if err != nil || json.Unmarshal(b, &out) != nil {
		return pointerCheckFile{}
	}
	return out
}

func writePointerCheck(dir string, f pointerCheckFile) error {
	path := filepath.Join(dir, pointerCheckFileName)
	if len(f.Silent) > 0 {
		return writePrivateJSON(path, f)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func probeFront(ctx context.Context, t frontTarget) frontVerdict {
	if strings.HasPrefix(t.url, "http://") {
		return frontPlain
	}
	v, _ := askFront(ctx, t, pointerProbeLimit)
	return v
}

func askFront(ctx context.Context, t frontTarget, limit time.Duration) (frontVerdict, front.Health) {
	v, health, _ := queryFront(ctx, t, limit)
	return v, health
}

func queryFront(ctx context.Context, t frontTarget, limit time.Duration) (frontVerdict, front.Health, error) {
	var health front.Health
	if validateLoopbackURL(t.url) != nil {
		return frontUnknown, health, nil
	}
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true}
	if strings.HasPrefix(t.url, "https://") {
		pem, err := os.ReadFile(t.trust)
		roots := x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(pem) {
			return frontUnknown, health, nil
		}
		if v := certificateCopyVerdict(t.trust, pem); v != frontAnswers {
			return v, health, nil
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var connected atomic.Bool
	limited = httptrace.WithClientTrace(limited, &httptrace.ClientTrace{ConnectDone: func(_, _ string, err error) {
		if err == nil {
			connected.Store(true)
		}
	}})
	req, err := http.NewRequestWithContext(limited, http.MethodGet, t.url+front.HealthPath, nil)
	if err != nil {
		return frontUnknown, health, nil
	}
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return failedProbe(ctx, err, connected.Load()), health, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return failedProbe(ctx, err, connected.Load()), health, err
	}
	if resp.StatusCode == http.StatusOK && json.Unmarshal(raw, &health) == nil && health.Front > 0 {
		return frontAnswers, health, nil
	}
	return frontHeldByOther, health, nil
}

func failedProbe(ctx context.Context, err error, connected bool) frontVerdict {
	var cert *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var timeout net.Error
	switch {
	case ctx.Err() != nil:
		return frontUnknown
	case errors.As(err, &cert), errors.As(err, &record), errors.Is(err, http.ErrSchemeMismatch):
		return frontHeldByOther
	case connected, errors.Is(err, syscall.ECONNREFUSED):
		return frontNotAnswering
	case errors.As(err, &timeout) && timeout.Timeout():
		return frontNotAnswering
	}
	return frontUnknown
}

func acquirePointerLock(dir string) (*lock.Lock, error) {
	return acquireNamedLock(dir, pointerLockName, 100)
}

func acquireNamedLock(dir, name string, tries int) (*lock.Lock, error) {
	for i := 0; ; i++ {
		l, err := lock.AcquireNamed(dir, name)
		if err == nil || !errors.Is(err, lock.ErrHeld) || i == tries {
			return l, err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func checkRouterPointers(ctx context.Context, flagDir string) pointerCheckResult {
	dir, err := resolveRouterDir(flagDir)
	if err != nil {
		return pointerCheckResult{}
	}
	return newPointerChecker(supervisedCaller()).check(ctx, dir)
}

func observeRouterPointers(ctx context.Context, flagDir string) pointerCheckResult {
	dir, err := resolveRouterDir(flagDir)
	if err != nil {
		return pointerCheckResult{}
	}
	out := newPointerChecker(true).check(ctx, dir)
	if f, ok := foreignServiceFront(ctx, dir); ok && !slices.Contains(out.Foreign, f) {
		out.Foreign = append(out.Foreign, f)
	}
	if f, ok := frontCertificateNotRenewed(ctx, dir); ok {
		out.Foreign = append(out.Foreign, f)
	}
	return out
}

func superviseRouterPointers(e env) {
	if dir, err := resolveRouterDir(""); err == nil {
		ctx, cancel := context.WithTimeout(e.ctx, pointerTickLimit)
		defer cancel()
		watched := e
		watched.ctx = ctx
		settleRouterPointers(watched, newPointerChecker(false), dir, pointerCheckEvery)
	}
}

func settleRouterPointers(e env, c pointerChecker, dir string, every time.Duration) {
	for {
		out := c.check(e.ctx, dir)
		if !out.Waiting {
			sayPointerCheck(e, out)
			return
		}
		if !sleepContext(e.ctx, every) {
			return
		}
	}
}

type routerPointerWatch struct{ busy chan struct{} }

func newRouterPointerWatch() *routerPointerWatch {
	return &routerPointerWatch{busy: make(chan struct{}, 1)}
}

func (w *routerPointerWatch) check(e env) {
	dir, err := resolveRouterDir("")
	if err != nil {
		return
	}
	w.run(e, newPointerChecker(false), dir, pointerCheckEvery)
}

func (w *routerPointerWatch) run(e env, c pointerChecker, dir string, every time.Duration) {
	select {
	case w.busy <- struct{}{}:
	default:
		return
	}
	go func() {
		defer func() { <-w.busy }()
		settleRouterPointers(e, c, dir, every)
	}()
}

func sayPointerCheck(e env, r pointerCheckResult) {
	for _, p := range append(r.Silent, r.Problems...) {
		e.errf("router_front_gone: %s", p)
	}
	if r.Direct > 0 {
		e.errf("router_front_gone: %s", routerDirectText(r.Direct))
	}
}
