package bb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
)

func loginRelated(name string) bool {
	for _, p := range []string{"claude-code", "codex"} {
		if strings.EqualFold(name, accounts.LoginDirectoryVariable(p)) || accounts.LoginSelector(p, []string{name}) != "" {
			return true
		}
	}
	return false
}

const (
	maxPluginFiles      = 5000
	maxPluginFileBytes  = 16 << 20
	maxPluginTotalBytes = 256 << 20
	maxListOutput       = 4 << 20
	PluginScanEvery     = 10 * time.Minute
)

type PluginScans struct {
	mu   sync.Mutex
	Now  func() time.Time
	seen map[string]pluginScan
}

type pluginScan struct {
	at    time.Time
	found bool
	err   error
}

var sharedPluginScans = &PluginScans{}

func (c *PluginScans) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *PluginScans) get(root string) (bool, error, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	got, ok := c.seen[root]
	now := c.now()
	if !ok || now.Before(got.at) || now.Sub(got.at) > PluginScanEvery {
		return false, nil, false
	}
	return got.found, got.err, true
}

func (c *PluginScans) put(root string, found bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen == nil {
		c.seen = map[string]pluginScan{}
	}
	c.seen[root] = pluginScan{at: c.now(), found: found, err: err}
}

var pluginCodeExtensions = map[string]bool{
	".js": true, ".mjs": true, ".cjs": true, ".jsx": true,
	".ts": true, ".mts": true, ".cts": true, ".tsx": true,
}

type CLIRunner func(ctx context.Context, args ...string) ([]byte, error)

type DefaultLoginProbe struct {
	Run      CLIRunner
	FS       func(root string) fs.FS
	projects map[string][]string
	failed   map[string]bool
	global   []string
	host     string
	places   map[string]threadPlace
	Scans    *PluginScans
}

type threadPlace struct {
	project string
	folder  string
	err     error
}

const (
	maxThreadsPerList  = 200
	projectReadsAtOnce = 8
)

func NewDefaultLoginProbe(cli string) *DefaultLoginProbe {
	return NewDefaultLoginProbeOn(cli, "")
}

func NewDefaultLoginProbeOn(cli, searchPath string) *DefaultLoginProbe {
	if cli == "" {
		cli = "bb"
	}
	return &DefaultLoginProbe{
		Run: func(ctx context.Context, args ...string) ([]byte, error) {
			a := New(config.BB{CLI: cli})
			a.Timeout = retryPluginTimeout
			a.searchPath = searchPath
			return a.exec(ctx, "", args...)
		},
		FS:    os.DirFS,
		Scans: sharedPluginScans,
	}
}

func (p *DefaultLoginProbe) Machine(ctx context.Context, threads ...string) error {
	var machines []struct {
		ID string `json:"id"`
	}
	if err := p.runJSON(ctx, &machines, "machine", "list", "--json"); err != nil {
		return err
	}
	if len(machines) != 1 || machines[0].ID == "" {
		return fmt.Errorf("bb lists %d machines", len(machines))
	}
	p.host, p.global = machines[0].ID, nil
	p.projects, p.failed = map[string][]string{}, map[string]bool{}
	var (
		global    []string
		globalErr error
		wg        sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		global, globalErr = p.loginNames(ctx, "machine", "env", "list", "--json")
	}()
	go func() {
		defer wg.Done()
		p.Load(ctx, threads)
	}()
	pluginErr := p.pluginsContributeNothing(ctx)
	wg.Wait()
	if globalErr == nil {
		globalErr = pluginErr
	}
	if globalErr != nil {
		p.host, p.places = "", nil
		return globalErr
	}
	p.global = global
	return nil
}

func (p *DefaultLoginProbe) Load(ctx context.Context, threads []string) {
	if p.host == "" {
		return
	}
	if p.places == nil {
		p.places = map[string]threadPlace{}
	}
	var want []string
	for _, t := range threads {
		if _, ok := p.places[t]; !ok && t != "" && !slices.Contains(want, t) {
			want = append(want, t)
		}
	}
	for start := 0; start < len(want); start += maxThreadsPerList {
		p.listThreads(ctx, want[start:min(start+maxThreadsPerList, len(want))])
	}
	p.readProjects(ctx)
}

func (p *DefaultLoginProbe) listThreads(ctx context.Context, chunk []string) {
	args := []string{"thread", "list", "--include-archived", "--include-hidden"}
	for _, t := range chunk {
		args = append(args, "--thread", t)
	}
	args = append(args, "--json")
	var rows []struct {
		ID                string `json:"id"`
		ProjectID         string `json:"projectId"`
		EnvironmentHostID string `json:"environmentHostId"`
		EnvironmentPath   string `json:"environmentPath"`
	}
	err := p.runJSON(ctx, &rows, args...)
	if err == nil && rows == nil {
		err = errors.New("bb did not list threads")
	}
	for _, t := range chunk {
		p.places[t] = threadPlace{err: err}
		if err != nil {
			continue
		}
		seen := 0
		for _, r := range rows {
			if r.ID == t {
				seen++
			}
		}
		if seen != 1 {
			p.places[t] = threadPlace{err: errors.New("bb did not name the thread's project")}
		}
	}
	if err != nil {
		return
	}
	for _, r := range rows {
		pl, ok := p.places[r.ID]
		if !ok || !slices.Contains(chunk, r.ID) || pl.err != nil {
			continue
		}
		switch {
		case r.ProjectID == "":
			pl.err = errors.New("bb did not name the thread's project")
		case r.EnvironmentHostID != p.host:
			pl.err = errors.New("the thread does not run on this machine")
		case !filepath.IsAbs(r.EnvironmentPath):
			pl.err = errors.New("bb did not name the thread's folder")
		default:
			pl.project, pl.folder = r.ProjectID, filepath.Clean(r.EnvironmentPath)
		}
		p.places[r.ID] = pl
	}
}

func (p *DefaultLoginProbe) readProjects(ctx context.Context) {
	var todo []string
	for _, pl := range p.places {
		if pl.err != nil || pl.project == "" || slices.Contains(todo, pl.project) {
			continue
		}
		if _, ok := p.projects[pl.project]; ok || p.failed[pl.project] {
			continue
		}
		todo = append(todo, pl.project)
	}
	slices.Sort(todo)
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		sem = make(chan struct{}, projectReadsAtOnce)
	)
	for _, project := range todo {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			names, err := p.loginNames(ctx, "machine", "env", "list", "--project", project, "--json")
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				p.failed[project] = true
				return
			}
			p.projects[project] = names
		}()
	}
	wg.Wait()
}

func (p *DefaultLoginProbe) Thread(ctx context.Context, thread string) ([]string, error) {
	if p.host == "" {
		return nil, errors.New("the machine was not checked")
	}
	p.Load(ctx, []string{thread})
	pl, ok := p.places[thread]
	if !ok {
		return nil, errors.New("bb did not name the thread's project")
	}
	if pl.err != nil {
		return nil, pl.err
	}
	names, read := p.projects[pl.project]
	if p.failed[pl.project] || !read {
		return nil, errors.New("the project's variables could not be read")
	}
	return mergeNames(p.global, names), nil
}

func (p *DefaultLoginProbe) ThreadFolder(thread string) string {
	if pl, ok := p.places[thread]; ok && pl.err == nil {
		return pl.folder
	}
	return ""
}

func mergeNames(a, b []string) []string {
	out := append([]string(nil), a...)
	for _, n := range b {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

func (p *DefaultLoginProbe) loginNames(ctx context.Context, args ...string) ([]string, error) {
	var list struct {
		Variables          *[]json.RawMessage `json:"variables"`
		InheritedVariables *[]json.RawMessage `json:"inheritedVariables"`
	}
	if err := p.runJSON(ctx, &list, args...); err != nil {
		return nil, err
	}
	if list.Variables == nil || list.InheritedVariables == nil {
		return nil, errors.New("bb did not list machine variables")
	}
	var out []string
	for _, raw := range append(append([]json.RawMessage{}, *list.Variables...), *list.InheritedVariables...) {
		var v struct {
			Name *string `json:"name"`
		}
		if json.Unmarshal(raw, &v) != nil || v.Name == nil {
			return nil, errors.New("bb listed a variable without a name")
		}
		if name := strings.ToUpper(*v.Name); loginRelated(name) && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out, nil
}

func (p *DefaultLoginProbe) pluginsContributeNothing(ctx context.Context) error {
	var list struct {
		Plugins *[]struct {
			ID      string `json:"id"`
			Enabled *bool  `json:"enabled"`
			RootDir string `json:"rootDir"`
		} `json:"plugins"`
	}
	if err := p.runJSON(ctx, &list, "plugin", "list", "--json"); err != nil {
		return err
	}
	if list.Plugins == nil {
		return errors.New("bb did not list plugins")
	}
	for _, pl := range *list.Plugins {
		if pl.Enabled == nil {
			return fmt.Errorf("plugin %s has no enabled state", pl.ID)
		}
		if !*pl.Enabled {
			continue
		}
		if !filepath.IsAbs(pl.RootDir) {
			return fmt.Errorf("plugin %s has no directory", pl.ID)
		}
		var (
			found, cached bool
			scanErr       error
		)
		if p.Scans != nil {
			found, scanErr, cached = p.Scans.get(pl.RootDir)
		}
		if !cached {
			found, scanErr = pluginContributesEnv(ctx, p.FS(pl.RootDir))
			if p.Scans != nil && ctx.Err() == nil {
				p.Scans.put(pl.RootDir, found, scanErr)
			}
		}
		if scanErr != nil {
			return fmt.Errorf("plugin %s: %w", pl.ID, scanErr)
		}
		if found {
			return fmt.Errorf("plugin %s contributes provider environment", pl.ID)
		}
	}
	return nil
}

func pluginBinLink(path string) bool {
	dir := pathpkg.Dir(path)
	return pathpkg.Base(dir) == ".bin" && pathpkg.Base(pathpkg.Dir(dir)) == "node_modules"
}

func pluginContributesEnv(ctx context.Context, fsys fs.FS) (bool, error) {
	files, total, found := 0, int64(0), false
	err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if pluginBinLink(path) {
				return nil
			}
			return fmt.Errorf("%s is a link, which is not followed", path)
		}
		if d.IsDir() {
			if path == "node_modules/@get-bb" || strings.HasSuffix(path, "/node_modules/@get-bb") || d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if !pluginCodeExtensions[filepath.Ext(path)] || strings.HasSuffix(path, ".d.ts") {
			return nil
		}
		if files++; files > maxPluginFiles {
			return errors.New("too many files to check")
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() > maxPluginFileBytes {
			return fmt.Errorf("%s is too large to check", path)
		}
		if total += info.Size(); total > maxPluginTotalBytes {
			return errors.New("too much code to check")
		}
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		if bytes.Contains(data, []byte("contributeEnv")) {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found, err
}

func (p *DefaultLoginProbe) runJSON(ctx context.Context, v any, args ...string) error {
	out, err := p.Run(ctx, args...)
	if err != nil {
		return fmt.Errorf("bb %s: %w", strings.Join(args, " "), err)
	}
	if len(out) > maxListOutput {
		return fmt.Errorf("bb %s: output too large", strings.Join(args, " "))
	}
	if err := json.Unmarshal(out, v); err != nil {
		return fmt.Errorf("bb %s: %w", strings.Join(args, " "), err)
	}
	return nil
}
