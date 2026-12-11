package main

import (
	"context"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/accountuse"
	bbadapter "github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
)

const (
	defaultLoginCacheFor = 2 * time.Minute
	defaultLoginKeepFor  = 10 * time.Minute
	defaultLoginBudget   = 20 * time.Second
)

type bbThreadRef struct {
	CLI    string
	Thread string
}

type defaultLoginProbe interface {
	Machine(ctx context.Context) error
	Thread(ctx context.Context, thread string) error
}

var newDefaultLoginProbe = func(cli string) defaultLoginProbe { return bbadapter.NewDefaultLoginProbe(cli) }

var bbDefaultLogins = defaultLoginsFromBB

type defaultLoginSnapshot struct {
	at      time.Time
	cli     string
	checked map[string]bool
}

var defaultLoginState struct {
	sync.Mutex
	snap    *defaultLoginSnapshot
	running bool
}

func defaultLoginsFromBB(refs []bbThreadRef, now time.Time, wait bool) map[string]time.Time {
	out := map[string]time.Time{}
	if len(refs) == 0 {
		return out
	}
	cli := refs[0].CLI
	threads := make([]string, 0, len(refs))
	for _, r := range refs {
		if r.CLI == cli && r.Thread != "" {
			threads = append(threads, r.Thread)
		}
	}
	s := &defaultLoginState
	s.Lock()
	snap := s.snap
	if !defaultLoginFresh(snap, cli, threads, now) {
		if wait {
			s.Unlock()
			snap = checkDefaultLogins(cli, threads, now)
			s.Lock()
			s.snap = snap
		} else if !s.running {
			s.running = true
			go func() {
				fresh := checkDefaultLogins(cli, threads, now)
				s.Lock()
				s.snap, s.running = fresh, false
				s.Unlock()
			}()
		}
	}
	s.Unlock()
	if snap == nil || snap.cli != cli || now.Before(snap.at) || now.Sub(snap.at) > defaultLoginKeepFor {
		return out
	}
	for _, t := range threads {
		if snap.checked[t] {
			out[t] = snap.at
		}
	}
	return out
}

func defaultLoginFresh(snap *defaultLoginSnapshot, cli string, threads []string, now time.Time) bool {
	if snap == nil || snap.cli != cli || now.Before(snap.at) || now.Sub(snap.at) > defaultLoginCacheFor {
		return false
	}
	for _, t := range threads {
		if _, ok := snap.checked[t]; !ok {
			return false
		}
	}
	return true
}

func checkDefaultLogins(cli string, threads []string, now time.Time) *defaultLoginSnapshot {
	snap := &defaultLoginSnapshot{at: now, cli: cli, checked: map[string]bool{}}
	ctx, cancel := context.WithTimeout(context.Background(), defaultLoginBudget)
	defer cancel()
	p := newDefaultLoginProbe(cli)
	machineOK := p.Machine(ctx) == nil
	for _, t := range threads {
		snap.checked[t] = machineOK && p.Thread(ctx, t) == nil
	}
	return snap
}

func bbThreadNeedingDefaultLogin(cfg *config.Config, activeTarget string, lo accountuse.LoopObservation) (bbThreadRef, bool) {
	active := activeAgentForLoop(cfg, activeTarget)
	if active.BB == nil || active.BB.Thread == "" || lo.StatedAccountID != "" || lo.ObservedMatchID != "" || lo.ObservedErr != nil {
		return bbThreadRef{}, false
	}
	if _, ok := lo.Observed.For(lo.ActiveProvider); ok {
		return bbThreadRef{}, false
	}
	return bbRef(active.BB), true
}

func bbRef(b *config.BB) bbThreadRef {
	cli := b.CLI
	if cli == "" {
		cli = config.DefaultBBCLI
	}
	return bbThreadRef{CLI: cli, Thread: b.Thread}
}

func applyDefaultLogins(obs []accountuse.LoopObservation, refs map[int]bbThreadRef, now time.Time, wait bool) {
	if len(refs) == 0 {
		return
	}
	list := make([]bbThreadRef, 0, len(refs))
	for _, r := range refs {
		list = append(list, r)
	}
	found := bbDefaultLogins(list, now, wait)
	for i, r := range refs {
		if at, ok := found[r.Thread]; ok {
			obs[i].DefaultLoginAt = &at
		}
	}
}
