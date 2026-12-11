package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
	bbadapter "github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

const (
	bbSettingsCacheFor = 2 * time.Minute
	bbSettingsKeepFor  = 3 * time.Minute
	bbSettingsBudget   = 20 * time.Second
)

type bbThreadRef struct {
	CLI        string
	SearchPath string
	Thread     string
}

type bbProgram struct {
	CLI        string
	SearchPath string
}

func (r bbThreadRef) program() bbProgram { return bbProgram{CLI: r.CLI, SearchPath: r.SearchPath} }

type bbSettingsProbe interface {
	Machine(ctx context.Context) error
	Load(ctx context.Context, threads []string)
	Thread(ctx context.Context, thread string) ([]string, error)
	ThreadFolder(thread string) string
}

var newBBSettingsProbe = func(p bbProgram) bbSettingsProbe {
	return bbadapter.NewDefaultLoginProbeOn(p.CLI, p.SearchPath)
}

var bbLoginSettings = bbLoginSettingsFromBB

type bbThreadSettings struct {
	readable bool
	names    []string
	folder   string
}

type bbSettingsSnapshot struct {
	at      time.Time
	program bbProgram
	threads map[string]bbThreadSettings
}

var bbSettingsState struct {
	sync.Mutex
	snap    *bbSettingsSnapshot
	running bool
}

func bbLoginSettingsFromBB(refs []bbThreadRef, now time.Time, wait bool) map[string]accountuse.BBSettings {
	out := map[string]accountuse.BBSettings{}
	if len(refs) == 0 {
		return out
	}
	prog := commonBBProgram(refs)
	var threads []string
	for _, r := range refs {
		if r.Thread == "" {
			continue
		}
		if r.program() != prog {
			out[r.Thread] = accountuse.BBSettings{At: now}
			continue
		}
		threads = append(threads, r.Thread)
	}
	s := &bbSettingsState
	s.Lock()
	snap := s.snap
	if !bbSettingsFresh(snap, prog, threads, now) {
		if wait {
			s.Unlock()
			snap = readBBSettings(prog, threads, now)
			s.Lock()
			s.snap = snap
		} else if !s.running {
			s.running = true
			go func() {
				fresh := readBBSettings(prog, threads, now)
				s.Lock()
				s.snap, s.running = fresh, false
				s.Unlock()
			}()
		}
	}
	s.Unlock()
	usable := snap != nil && snap.program == prog && !now.Before(snap.at) && now.Sub(snap.at) <= bbSettingsKeepFor
	for _, t := range threads {
		got, ok := bbThreadSettings{}, false
		if usable {
			got, ok = snap.threads[t]
		}
		if !ok {
			out[t] = accountuse.BBSettings{At: now}
			continue
		}
		out[t] = accountuse.BBSettings{At: snap.at, Readable: got.readable, Names: got.names, Folder: got.folder}
	}
	return out
}

func bbSettingsFresh(snap *bbSettingsSnapshot, prog bbProgram, threads []string, now time.Time) bool {
	if snap == nil || snap.program != prog || now.Before(snap.at) || now.Sub(snap.at) > bbSettingsCacheFor {
		return false
	}
	for _, t := range threads {
		if _, ok := snap.threads[t]; !ok {
			return false
		}
	}
	return true
}

func readBBSettings(prog bbProgram, threads []string, now time.Time) *bbSettingsSnapshot {
	snap := &bbSettingsSnapshot{at: now, program: prog, threads: map[string]bbThreadSettings{}}
	ctx, cancel := context.WithTimeout(context.Background(), bbSettingsBudget)
	defer cancel()
	p := newBBSettingsProbe(prog)
	machineOK := p.Machine(ctx) == nil
	if machineOK {
		p.Load(ctx, threads)
	}
	for _, t := range threads {
		if !machineOK {
			snap.threads[t] = bbThreadSettings{}
			continue
		}
		names, err := p.Thread(ctx, t)
		snap.threads[t] = bbThreadSettings{readable: err == nil, names: names, folder: p.ThreadFolder(t)}
	}
	return snap
}

func commonBBProgram(refs []bbThreadRef) bbProgram {
	count := map[bbProgram]int{}
	var best bbProgram
	found := false
	less := func(a, b bbProgram) bool {
		return a.CLI < b.CLI || (a.CLI == b.CLI && a.SearchPath < b.SearchPath)
	}
	for _, r := range refs {
		if r.Thread == "" {
			continue
		}
		p := r.program()
		count[p]++
		if !found || count[p] > count[best] || (count[p] == count[best] && less(p, best)) {
			best, found = p, true
		}
	}
	return best
}

func bbThreadForSettings(cfg *config.Config, activeTarget string, lo accountuse.LoopObservation) (bbThreadRef, bool) {
	active := activeAgentForLoop(cfg, activeTarget)
	if active.BB == nil || active.BB.Thread == "" || lo.StatedAccountID != "" {
		return bbThreadRef{}, false
	}
	return bbRef(active.BB), true
}

type bbProgramSource struct {
	stateDir string
	recorded string
}

func resolveBBPrograms(refs map[int]bbThreadRef, sources []bbProgramSource) {
	resolved := map[string]bbProgram{}
	for i, r := range refs {
		if strings.ContainsRune(r.CLI, '/') || strings.ContainsRune(r.CLI, os.PathSeparator) || filepath.IsAbs(r.CLI) {
			continue
		}
		p, ok := resolved[r.CLI]
		if !ok {
			p = findBBProgram(r.CLI, sources)
			resolved[r.CLI] = p
		}
		r.CLI, r.SearchPath = p.CLI, p.SearchPath
		refs[i] = r
	}
}

func findBBProgram(name string, sources []bbProgramSource) bbProgram {
	if _, err := exec.LookPath(name); err == nil {
		return bbProgram{CLI: name}
	}
	for _, src := range sources {
		rec, err := state.LoadBBProgram(src.stateDir)
		if err != nil || rec == nil || filepath.Base(rec.Path) != name || !supervise.UsableCLIPath(rec.Path) {
			continue
		}
		if searchPath := absoluteSearchPath(rec.SearchPath); searchPath != "" {
			return bbProgram{CLI: rec.Path, SearchPath: searchPath}
		}
	}
	for _, src := range sources {
		if cli, ok := supervise.ReachableBBCLI(name, src.recorded); ok {
			return bbProgram{CLI: cli}
		}
	}
	return bbProgram{CLI: name}
}

func absoluteSearchPath(searchPath string) string {
	var keep []string
	for _, dir := range filepath.SplitList(searchPath) {
		if filepath.IsAbs(dir) {
			keep = append(keep, dir)
		}
	}
	return strings.Join(keep, string(os.PathListSeparator))
}
func bbRef(b *config.BB) bbThreadRef {
	cli := b.CLI
	if cli == "" {
		cli = config.DefaultBBCLI
	}
	return bbThreadRef{CLI: cli, Thread: b.Thread}
}

func applyBBSettings(obs []accountuse.LoopObservation, refs map[int]bbThreadRef, now time.Time, wait bool) {
	if len(refs) == 0 {
		return
	}
	list := make([]bbThreadRef, 0, len(refs))
	for _, r := range refs {
		list = append(list, r)
	}
	found := bbLoginSettings(list, now, wait)
	for i, r := range refs {
		if bs, ok := found[r.Thread]; ok {
			bs.Setting = bbProjectLoginSetting(obs[i].ActiveProvider, bs)
			obs[i].BBSettings = &bs
		}
	}
}

func bbProjectLoginSetting(provider string, bs accountuse.BBSettings) string {
	if !bs.Readable {
		return ""
	}
	if !filepath.IsAbs(bs.Folder) {
		return "the thread's folder is unknown"
	}
	dirs := accounts.ProjectDirectories(bs.Folder)
	switch provider {
	case "claude-code":
		return accounts.ClaudeSettingsSelector(accounts.ClaudeSettingsPaths("", dirs...))
	case "codex":
		return accounts.CodexConfigSelector(accounts.CodexConfigPaths("", dirs...))
	}
	return ""
}
