package bb

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

type fakeBB struct {
	machines   string
	global     string
	project    string
	plugins    string
	thread     string
	failOn     string
	calls      []string
	pluginTree map[string]fstest.MapFS
}

func (f *fakeBB) run(_ context.Context, args ...string) ([]byte, error) {
	cmd := strings.Join(args, " ")
	f.calls = append(f.calls, cmd)
	if f.failOn != "" && strings.HasPrefix(cmd, f.failOn) {
		return nil, errors.New("exit status 1")
	}
	switch {
	case cmd == "machine list --json":
		return []byte(f.machines), nil
	case cmd == "machine env list --json":
		return []byte(f.global), nil
	case strings.HasPrefix(cmd, "machine env list --project proj_example --json"):
		return []byte(f.project), nil
	case cmd == "plugin list --json":
		return []byte(f.plugins), nil
	case cmd == "thread show thr_example --json":
		return []byte(f.thread), nil
	}
	return nil, errors.New("unexpected command " + cmd)
}

func (f *fakeBB) probe() *DefaultLoginProbe {
	return &DefaultLoginProbe{Run: f.run, FS: func(root string) fs.FS {
		if t, ok := f.pluginTree[root]; ok {
			return t
		}
		return fstest.MapFS{}
	}}
}

func cleanBB() *fakeBB {
	return &fakeBB{
		machines: `[{"id":"host_example"}]`,
		global:   `{"variables":[],"inheritedVariables":[]}`,
		project:  `{"variables":[{"name":"EXAMPLE_TOKEN"}],"inheritedVariables":[]}`,
		plugins: `{"plugins":[
			{"id":"provider-codex","enabled":true,"rootDir":"/example/plugins/provider-codex"},
			{"id":"own-plugin","enabled":true,"rootDir":"/example/plugins/own"},
			{"id":"proxy","enabled":false,"rootDir":"/example/plugins/proxy"}
		]}`,
		thread: `{"thread":{"id":"thr_example","projectId":"proj_example"},"environment":{"hostId":"host_example"}}`,
		pluginTree: map[string]fstest.MapFS{
			"/example/plugins/provider-codex": {"dist/server.js": {Data: []byte("bb.providers.register()")}},
			"/example/plugins/own": {
				"server.ts": {Data: []byte("export default {}")},
				"node_modules/@get-bb/plugin-sdk/dist/testing/index.js": {Data: []byte("experimental_contributeEnv")},
				"skills/notes.md":   {Data: []byte("experimental_contributeEnv")},
				"types/plugin.d.ts": {Data: []byte("experimental_contributeEnv")},
			},
			"/example/plugins/proxy": {"dist/server.js": {Data: []byte("bb.providers.experimental_contributeEnv('codex', f)")}},
		},
	}
}

func TestDefaultLoginConfirmedWhenNothingSetsADirectory(t *testing.T) {
	f := cleanBB()
	p := f.probe()
	if err := p.Machine(context.Background()); err != nil {
		t.Fatalf("Machine: %v", err)
	}
	if err := p.Thread(context.Background(), "thr_example"); err != nil {
		t.Fatalf("Thread: %v", err)
	}
	if err := p.Thread(context.Background(), "thr_example"); err != nil {
		t.Fatalf("Thread again: %v", err)
	}
	projectReads := 0
	for _, c := range f.calls {
		if strings.Contains(c, "--project") {
			projectReads++
		}
	}
	if projectReads != 1 {
		t.Fatalf("project variables read %d times: %v", projectReads, f.calls)
	}
}

func TestDefaultLoginUnknown(t *testing.T) {
	cases := []struct {
		name   string
		change func(*fakeBB)
		thread bool
	}{
		{name: "a second machine", change: func(f *fakeBB) { f.machines = `[{"id":"host_example"},{"id":"host_other"}]` }},
		{name: "CODEX_HOME set for every project", change: func(f *fakeBB) {
			f.global = `{"variables":[{"name":"CODEX_HOME"}],"inheritedVariables":[]}`
		}},
		{name: "CLAUDE_CONFIG_DIR set for every project", change: func(f *fakeBB) {
			f.global = `{"variables":[{"name":"CLAUDE_CONFIG_DIR"}],"inheritedVariables":[]}`
		}},
		{name: "a variable without a name", change: func(f *fakeBB) {
			f.global = `{"variables":[{"key":"CODEX_HOME"}],"inheritedVariables":[]}`
		}},
		{name: "a list without variables", change: func(f *fakeBB) { f.global = `{"builtInGit":{}}` }},
		{name: "an enabled plugin contributes environment", change: func(f *fakeBB) {
			f.plugins = strings.Replace(f.plugins, `"enabled":false`, `"enabled":true`, 1)
		}},
		{name: "a plugin without a directory", change: func(f *fakeBB) {
			f.plugins = `{"plugins":[{"id":"own-plugin","enabled":true,"rootDir":""}]}`
		}},
		{name: "a plugin without an enabled state", change: func(f *fakeBB) {
			f.plugins = `{"plugins":[{"id":"own-plugin","rootDir":"/example/plugins/own"}]}`
		}},
		{name: "the plugin list fails", change: func(f *fakeBB) { f.failOn = "plugin list" }},
		{name: "the machine list fails", change: func(f *fakeBB) { f.failOn = "machine list" }},
		{name: "the project sets CODEX_HOME", thread: true, change: func(f *fakeBB) {
			f.project = `{"variables":[],"inheritedVariables":[{"name":"codex_home"}]}`
		}},
		{name: "the thread runs on another machine", thread: true, change: func(f *fakeBB) {
			f.thread = `{"thread":{"id":"thr_example","projectId":"proj_example"},"environment":{"hostId":"host_other"}}`
		}},
		{name: "the thread has no environment", thread: true, change: func(f *fakeBB) {
			f.thread = `{"thread":{"id":"thr_example","projectId":"proj_example"},"environment":null}`
		}},
		{name: "bb answers for another thread", thread: true, change: func(f *fakeBB) {
			f.thread = `{"thread":{"id":"thr_other","projectId":"proj_example"},"environment":{"hostId":"host_example"}}`
		}},
		{name: "the project list fails", thread: true, change: func(f *fakeBB) { f.failOn = "machine env list --project" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := cleanBB()
			tc.change(f)
			p := f.probe()
			merr := p.Machine(context.Background())
			if !tc.thread {
				if merr == nil {
					t.Fatal("the machine check passed")
				}
				if p.Thread(context.Background(), "thr_example") == nil {
					t.Fatal("a thread passed after the machine check failed")
				}
				return
			}
			if merr != nil {
				t.Fatalf("Machine: %v", merr)
			}
			if p.Thread(context.Background(), "thr_example") == nil {
				t.Fatal("the thread check passed")
			}
		})
	}
}

func TestPluginScanReadsOnlyThePluginsOwnCode(t *testing.T) {
	cases := []struct {
		name string
		fsys fstest.MapFS
		want bool
	}{
		{name: "a bundle that registers", fsys: fstest.MapFS{"dist/server.js": {Data: []byte("experimental_contributeEnv(")}}, want: true},
		{name: "TypeScript source that registers", fsys: fstest.MapFS{"src/env.ts": {Data: []byte("bb.providers.experimental_contributeEnv(")}}, want: true},
		{name: "a dependency that registers", fsys: fstest.MapFS{"node_modules/example-proxy/index.js": {Data: []byte("experimental_contributeEnv(")}}, want: true},
		{name: "the SDK, docs and type declarations", fsys: fstest.MapFS{
			"node_modules/@get-bb/plugin-sdk/index.js":                   {Data: []byte("experimental_contributeEnv")},
			"node_modules/example/node_modules/@get-bb/plugin-sdk/a.mjs": {Data: []byte("experimental_contributeEnv")},
			"README.md":    {Data: []byte("experimental_contributeEnv")},
			"types/x.d.ts": {Data: []byte("experimental_contributeEnv")},
		}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := pluginContributesEnv(context.Background(), tc.fsys)
			if err != nil || got != tc.want {
				t.Fatalf("got %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestPluginScanRefusesALink(t *testing.T) {
	root := t.TempDir()
	elsewhere := t.TempDir()
	if err := os.WriteFile(filepath.Join(elsewhere, "server.js"), []byte("bb.providers.experimental_contributeEnv('codex', f)"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(root, "dist")); err != nil {
		t.Skipf("links unavailable: %v", err)
	}
	found, err := pluginContributesEnv(context.Background(), os.DirFS(root))
	if err == nil || found {
		t.Fatalf("a linked folder was read as contributing nothing: found=%v err=%v", found, err)
	}
}
