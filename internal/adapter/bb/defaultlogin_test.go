package bb

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/looptender/looptender/internal/testpath"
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
	mu         sync.Mutex
}

func (f *fakeBB) run(_ context.Context, args ...string) ([]byte, error) {
	cmd := strings.Join(args, " ")
	f.mu.Lock()
	defer f.mu.Unlock()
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
	case cmd == "thread list --include-archived --include-hidden --thread thr_example --json":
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
		plugins: testpath.InText(`{"plugins":[
			{"id":"provider-codex","enabled":true,"rootDir":"/example/plugins/provider-codex"},
			{"id":"own-plugin","enabled":true,"rootDir":"/example/plugins/own"},
			{"id":"proxy","enabled":false,"rootDir":"/example/plugins/proxy"}
		]}`, "/example"),
		thread: testpath.InText(`[{"id":"thr_example","projectId":"proj_example","environmentHostId":"host_example","environmentPath":"/example/projects/example"}]`, "/example"),
		pluginTree: map[string]fstest.MapFS{
			testpath.Abs("/example/plugins/provider-codex"): {"dist/server.js": {Data: []byte("bb.providers.register()")}},
			testpath.Abs("/example/plugins/own"): {
				"server.ts": {Data: []byte("export default {}")},
				"node_modules/@get-bb/plugin-sdk/dist/testing/index.js": {Data: []byte("experimental_contributeEnv")},
				"skills/notes.md":   {Data: []byte("experimental_contributeEnv")},
				"types/plugin.d.ts": {Data: []byte("experimental_contributeEnv")},
			},
			testpath.Abs("/example/plugins/proxy"): {"dist/server.js": {Data: []byte("bb.providers.experimental_contributeEnv('codex', f)")}},
		},
	}
}

func TestBBSettingsNameNoLoginVariable(t *testing.T) {
	f := cleanBB()
	p := f.probe()
	if err := p.Machine(context.Background()); err != nil {
		t.Fatalf("Machine: %v", err)
	}
	for range 2 {
		names, err := p.Thread(context.Background(), "thr_example")
		if err != nil || len(names) != 0 {
			t.Fatalf("Thread: %v %v", names, err)
		}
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

func TestBBSettingsNameEveryLoginVariable(t *testing.T) {
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CLAUDE_SECURESTORAGE_CONFIG_DIR", "CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_PROFILE", "CLAUDE_CODE_USE_BEDROCK", "ANTHROPIC_EXAMPLE_NEW", "CODEX_HOME", "CODEX_API_KEY", "OPENAI_API_KEY", "OPENAI_EXAMPLE_NEW"} {
		for _, where := range []string{"global", "project", "inherited"} {
			f := cleanBB()
			list := `{"variables":[{"name":"` + name + `"}],"inheritedVariables":[]}`
			switch where {
			case "global":
				f.global = list
			case "project":
				f.project = list
			default:
				f.project = `{"variables":[],"inheritedVariables":[{"name":"` + strings.ToLower(name) + `"}]}`
			}
			p := f.probe()
			if err := p.Machine(context.Background()); err != nil {
				t.Fatalf("%s %s: Machine: %v", name, where, err)
			}
			names, err := p.Thread(context.Background(), "thr_example")
			if err != nil || len(names) != 1 || names[0] != name {
				t.Fatalf("%s %s: %v %v", name, where, names, err)
			}
		}
	}
	f := cleanBB()
	f.global = `{"variables":[{"name":"EXAMPLE_UNRELATED"},{"name":"ANTHROPIC_MODEL"}],"inheritedVariables":[]}`
	p := f.probe()
	if err := p.Machine(context.Background()); err != nil {
		t.Fatalf("Machine: %v", err)
	}
	if names, err := p.Thread(context.Background(), "thr_example"); err != nil || len(names) != 0 {
		t.Fatalf("names with nothing to do with login: %v %v", names, err)
	}
}

func TestBBSettingsUnverifiable(t *testing.T) {
	cases := []struct {
		name   string
		change func(*fakeBB)
		thread bool
	}{
		{name: "a second machine", change: func(f *fakeBB) { f.machines = `[{"id":"host_example"},{"id":"host_other"}]` }},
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
		{name: "the thread runs on another machine", thread: true, change: func(f *fakeBB) {
			f.thread = `[{"id":"thr_example","projectId":"proj_example","environmentHostId":"host_other","environmentPath":"/example/projects/example"}]`
		}},
		{name: "the thread has no folder", thread: true, change: func(f *fakeBB) {
			f.thread = `[{"id":"thr_example","projectId":"proj_example","environmentHostId":"host_example","environmentPath":""}]`
		}},
		{name: "the thread has no environment", thread: true, change: func(f *fakeBB) {
			f.thread = `[{"id":"thr_example","projectId":"proj_example"}]`
		}},
		{name: "the thread has no project", thread: true, change: func(f *fakeBB) {
			f.thread = `[{"id":"thr_example","environmentHostId":"host_example","environmentPath":"/example/projects/example"}]`
		}},
		{name: "bb lists the thread twice", thread: true, change: func(f *fakeBB) {
			f.thread = strings.Replace(f.thread, "]", ","+f.thread[1:], 1)
		}},
		{name: "bb answers with an error object", thread: true, change: func(f *fakeBB) {
			f.thread = `{"ok":false,"error":{"code":"example","message":"example"}}`
		}},
		{name: "the thread list fails", thread: true, change: func(f *fakeBB) { f.failOn = "thread list" }},
		{name: "bb answers for another thread", thread: true, change: func(f *fakeBB) {
			f.thread = `[{"id":"thr_other","projectId":"proj_example","environmentHostId":"host_example","environmentPath":"/example/projects/example"}]`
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
				if _, err := p.Thread(context.Background(), "thr_example"); err == nil {
					t.Fatal("a thread passed after the machine check failed")
				}
				return
			}
			if merr != nil {
				t.Fatalf("Machine: %v", merr)
			}
			if _, err := p.Thread(context.Background(), "thr_example"); err == nil {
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

func TestPluginScanRunsAtMostEveryTenMinutes(t *testing.T) {
	now := time.Date(2030, 1, 7, 12, 0, 0, 0, time.UTC)
	scans := &PluginScans{Now: func() time.Time { return now }}
	f := cleanBB()
	reads := 0
	tree := fstest.MapFS{"server.js": {Data: []byte("export default {}")}}
	run := func() error {
		p := f.probe()
		p.Scans = scans
		p.FS = func(root string) fs.FS {
			reads++
			return tree
		}
		return p.Machine(context.Background())
	}
	f.plugins = testpath.InText(`{"plugins":[{"id":"example","enabled":true,"rootDir":"/example/plugins/example"}]}`, "/example")
	for _, step := range []time.Duration{0, 2 * time.Minute, 7 * time.Minute} {
		now = now.Add(step)
		if err := run(); err != nil {
			t.Fatalf("Machine: %v", err)
		}
	}
	if reads != 1 {
		t.Fatalf("scanned %d times within ten minutes", reads)
	}
	now = now.Add(2 * time.Minute)
	if err := run(); err != nil || reads != 2 {
		t.Fatalf("not scanned again after ten minutes: %d %v", reads, err)
	}
}

func TestPluginScanStopsAtItsCaps(t *testing.T) {
	many := fstest.MapFS{}
	for i := range maxPluginFiles + 1 {
		many[fmt.Sprintf("lib/f%05d.js", i)] = &fstest.MapFile{Data: []byte("x")}
	}
	if _, err := pluginContributesEnv(context.Background(), many); err == nil {
		t.Fatal("more files than the cap were scanned")
	}
	big := fstest.MapFS{"server.js": {Data: make([]byte, maxPluginFileBytes+1)}}
	if _, err := pluginContributesEnv(context.Background(), big); err == nil {
		t.Fatal("a file over the cap was scanned")
	}
}

func TestPluginScanKeepsAFailedScanForTenMinutes(t *testing.T) {
	now := time.Date(2030, 1, 7, 12, 0, 0, 0, time.UTC)
	scans := &PluginScans{Now: func() time.Time { return now }}
	f := cleanBB()
	reads := 0
	tree := fstest.MapFS{"server.js": {Data: make([]byte, maxPluginFileBytes+1)}}
	run := func() error {
		p := f.probe()
		p.Scans = scans
		p.FS = func(root string) fs.FS {
			reads++
			return tree
		}
		return p.Machine(context.Background())
	}
	f.plugins = testpath.InText(`{"plugins":[{"id":"example","enabled":true,"rootDir":"/example/plugins/example"}]}`, "/example")
	for _, step := range []time.Duration{0, 2 * time.Minute, 7 * time.Minute} {
		now = now.Add(step)
		if err := run(); err == nil {
			t.Fatal("an over-cap plugin read as contributing nothing")
		}
	}
	if reads != 1 {
		t.Fatalf("a failed scan ran %d times within ten minutes", reads)
	}
	now = now.Add(2 * time.Minute)
	if err := run(); err == nil || reads != 2 {
		t.Fatalf("not scanned again after ten minutes: %d %v", reads, err)
	}
}

func TestPluginScanDoesNotKeepACancelledScan(t *testing.T) {
	scans := &PluginScans{}
	f := cleanBB()
	reads := 0
	f.plugins = testpath.InText(`{"plugins":[{"id":"example","enabled":true,"rootDir":"/example/plugins/example"}]}`, "/example")
	run := func(ctx context.Context) error {
		p := f.probe()
		p.Scans = scans
		p.FS = func(root string) fs.FS {
			reads++
			return fstest.MapFS{"server.js": {Data: []byte("export default {}")}}
		}
		return p.Machine(ctx)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = run(ctx)
	if _, _, cached := scans.get(testpath.Abs("/example/plugins/example")); cached {
		t.Fatal("a cancelled scan was kept")
	}
}

func TestPluginScanSkipsLinksUnderNodeModulesBin(t *testing.T) {
	root := t.TempDir()
	elsewhere := t.TempDir()
	if err := os.WriteFile(filepath.Join(elsewhere, "cli.js"), []byte("bb.providers.experimental_contributeEnv('codex', f)"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"node_modules/.bin", "node_modules/example-tool/node_modules/.bin", "lib/.bin", "node_modules/example-tool/bin"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "server.js"), []byte("export default {}"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := func(rel string) {
		t.Helper()
		if err := os.Symlink(filepath.Join(elsewhere, "cli.js"), filepath.Join(root, rel)); err != nil {
			t.Skipf("links unavailable: %v", err)
		}
	}
	link("node_modules/.bin/example-tool")
	link("node_modules/example-tool/node_modules/.bin/example-inner")
	found, err := pluginContributesEnv(context.Background(), os.DirFS(root))
	if err != nil || found {
		t.Fatalf("links under node_modules/.bin were not skipped: found=%v err=%v", found, err)
	}
	for _, rel := range []string{"lib/.bin/example-tool", "node_modules/example-tool/bin/example-tool"} {
		link(rel)
		found, err := pluginContributesEnv(context.Background(), os.DirFS(root))
		if err == nil || found {
			t.Fatalf("a link at %s was read as contributing nothing: found=%v err=%v", rel, found, err)
		}
		if err := os.Remove(filepath.Join(root, rel)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBBSettingsReadEveryThreadInOneList(t *testing.T) {
	f := cleanBB()
	var mu sync.Mutex
	var calls []string
	rows := testpath.InText(`[
		{"id":"thr_example_a","projectId":"proj_example_one","environmentHostId":"host_example","environmentPath":"/example/projects/a"},
		{"id":"thr_example_b","projectId":"proj_example_one","environmentHostId":"host_example","environmentPath":"/example/projects/b"},
		{"id":"thr_example_c","projectId":"proj_example_two","environmentHostId":"host_example","environmentPath":"/example/projects/c"},
		{"id":"thr_example_d","projectId":"proj_example_three","environmentHostId":"host_other","environmentPath":"/example/projects/d"}
	]`, "/example")
	p := f.probe()
	p.Run = func(ctx context.Context, args ...string) ([]byte, error) {
		cmd := strings.Join(args, " ")
		mu.Lock()
		calls = append(calls, cmd)
		mu.Unlock()
		switch {
		case strings.HasPrefix(cmd, "thread list "):
			return []byte(rows), nil
		case cmd == "machine env list --project proj_example_one --json":
			return []byte(`{"variables":[{"name":"CODEX_HOME"}],"inheritedVariables":[]}`), nil
		case cmd == "machine env list --project proj_example_two --json":
			return []byte(`{"variables":[],"inheritedVariables":[]}`), nil
		}
		return f.run(ctx, args...)
	}
	if err := p.Machine(context.Background()); err != nil {
		t.Fatalf("Machine: %v", err)
	}
	threads := []string{"thr_example_a", "thr_example_b", "thr_example_c", "thr_example_d", "thr_example_missing"}
	p.Load(context.Background(), threads)
	got := map[string]string{}
	for _, th := range threads {
		names, err := p.Thread(context.Background(), th)
		got[th] = fmt.Sprintf("%v %t %s", names, err != nil, p.ThreadFolder(th))
	}
	want := map[string]string{
		"thr_example_a":       "[CODEX_HOME] false " + testpath.Abs("/example/projects/a"),
		"thr_example_b":       "[CODEX_HOME] false " + testpath.Abs("/example/projects/b"),
		"thr_example_c":       "[] false " + testpath.Abs("/example/projects/c"),
		"thr_example_d":       "[] true ",
		"thr_example_missing": "[] true ",
	}
	for th, w := range want {
		if got[th] != w {
			t.Errorf("%s: got %q, want %q", th, got[th], w)
		}
	}
	lists, projects := 0, map[string]int{}
	for _, c := range calls {
		if strings.HasPrefix(c, "thread list ") {
			lists++
			if c != "thread list --include-archived --include-hidden --thread thr_example_a --thread thr_example_b --thread thr_example_c --thread thr_example_d --thread thr_example_missing --json" {
				t.Errorf("thread list call %q", c)
			}
		}
		if strings.Contains(c, "--project") {
			projects[c]++
		}
		if strings.HasPrefix(c, "thread show") {
			t.Errorf("asked about one thread at a time: %q", c)
		}
	}
	if lists != 1 || len(projects) != 2 || projects["machine env list --project proj_example_one --json"] != 1 {
		t.Fatalf("lists %d, project reads %v", lists, projects)
	}
}

func TestBBSettingsThreadsWithoutHostAndFolderReadUnknown(t *testing.T) {
	f := cleanBB()
	p := f.probe()
	rows := `[{"id":"thr_example_a","projectId":"proj_example"},{"id":"thr_example_b","projectId":"proj_example","environmentId":"env_example"}]`
	p.Run = func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] == "thread" {
			return []byte(rows), nil
		}
		return f.run(ctx, args...)
	}
	if err := p.Machine(context.Background()); err != nil {
		t.Fatalf("Machine: %v", err)
	}
	p.Load(context.Background(), []string{"thr_example_a", "thr_example_b"})
	for _, th := range []string{"thr_example_a", "thr_example_b"} {
		if names, err := p.Thread(context.Background(), th); err == nil || p.ThreadFolder(th) != "" {
			t.Errorf("%s was read without its machine and folder: %v", th, names)
		}
	}
}

func TestBBSettingsReadVariablesAtOnce(t *testing.T) {
	f := cleanBB()
	const projects = 6
	var threads []string
	var rows []string
	for i := range projects {
		th := fmt.Sprintf("thr_example_%d", i)
		threads = append(threads, th)
		rows = append(rows, fmt.Sprintf(`{"id":%q,"projectId":"proj_example_%d","environmentHostId":"host_example","environmentPath":%q}`, th, i, testpath.Abs(fmt.Sprintf("/example/projects/%d", i))))
	}
	var (
		mu       sync.Mutex
		calls    []string
		inFlight int
		all      = make(chan struct{})
	)
	p := f.probe()
	p.Run = func(ctx context.Context, args ...string) ([]byte, error) {
		cmd := strings.Join(args, " ")
		mu.Lock()
		calls = append(calls, cmd)
		mu.Unlock()
		switch {
		case strings.HasPrefix(cmd, "thread list "):
			return []byte("[" + strings.Join(rows, ",") + "]"), nil
		case strings.HasPrefix(cmd, "machine env list"):
			mu.Lock()
			if inFlight++; inFlight == projects+1 {
				close(all)
			}
			mu.Unlock()
			select {
			case <-all:
			case <-time.After(5 * time.Second):
				return nil, errors.New("variable reads ran one after another")
			}
			return []byte(`{"variables":[],"inheritedVariables":[]}`), nil
		}
		return f.run(ctx, args...)
	}
	if err := p.Machine(context.Background(), threads...); err != nil {
		t.Fatalf("Machine: %v", err)
	}
	for _, th := range threads {
		if _, err := p.Thread(context.Background(), th); err != nil {
			t.Fatalf("%s: %v", th, err)
		}
	}
	counts := map[string]int{}
	for _, c := range calls {
		counts[strings.Join(strings.Fields(c)[:min(3, len(strings.Fields(c)))], " ")]++
	}
	want := map[string]int{"machine list --json": 1, "plugin list --json": 1, "thread list --include-archived": 1, "machine env list": projects + 1}
	if fmt.Sprint(counts) != fmt.Sprint(want) {
		t.Fatalf("calls %v, want %v", counts, want)
	}
}
