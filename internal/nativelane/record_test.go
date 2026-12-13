package nativelane

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

const (
	exampleHead = "2222222222222222222222222222222222222222"
	exampleBase = "1111111111111111111111111111111111111111"
	exampleTool = "3333333333333333333333333333333333333333"
)

var exampleObserved = time.Date(2030, 1, 2, 4, 6, 0, 0, time.UTC)

var exampleBuild = Build{Version: "0.5.0-example", Commit: exampleTool}

type gitFixture struct {
	common, gitDir string
}

func (g gitFixture) setHead(t *testing.T, content string) {
	t.Helper()
	os.Remove(filepath.Join(g.gitDir, "HEAD"))
	if err := os.WriteFile(filepath.Join(g.gitDir, "HEAD"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (g gitFixture) setRef(t *testing.T, ref, sha string) {
	t.Helper()
	p := filepath.Join(g.common, filepath.FromSlash(ref))
	os.MkdirAll(filepath.Dir(p), 0o700)
	if err := os.WriteFile(p, []byte(sha+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func recordFixture(t *testing.T) (string, Lane, SpawnFacts, gitFixture) {
	t.Helper()
	dir := t.TempDir()
	wt := filepath.Join(LaneDir(dir, "docs"), "worktree")
	common := filepath.Join(dir, "repo", ".git")
	g := gitFixture{common: common, gitDir: filepath.Join(common, "worktrees", "worktree")}
	for _, d := range []string{wt, g.gitDir, OutDir(dir, "docs")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+g.gitDir+"\n"), 0o600)
	os.WriteFile(filepath.Join(g.gitDir, "commondir"), []byte("../..\n"), 0o600)
	g.setHead(t, "ref: refs/heads/lt/docs\n")
	g.setRef(t, "refs/heads/lt/docs", exampleHead)
	os.WriteFile(HandoffPath(dir, "docs"), []byte(`{"declaredBy":"docs"}`), 0o600)
	os.WriteFile(filepath.Join(OutDir(dir, "docs"), ReportName), []byte("Fictional report.\n"), 0o600)
	os.WriteFile(filepath.Join(LaneDir(dir, "docs"), PromptName), []byte("Fictional brief with a private marker: rocinante-personal\n"), 0o600)
	settled := time.Date(2030, 1, 2, 4, 5, 6, 789, time.UTC)
	l := Lane{ID: "docs", Loop: "example-coordinator", Route: "rocinante-personal", Adapter: "claude", Backend: BackendHeadless,
		Repo: "/private/example/app", Base: "origin/main", Branch: "lt/docs", Worktree: wt,
		SpawnedAt: time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC), State: Settled, Outcome: "complete", SettledAt: &settled}
	clean, digest, _ := sanitizeRemote("https://example-user:example-token@git.example.com/example/app.git?access_token=example#frag")
	sp := SpawnFacts{Format: spawnFactsFormat, BaseCommit: exampleBase, GitDir: g.gitDir, CommonDir: common, RemoteURL: clean, RemoteSha256: digest}
	return dir, l, sp, g
}

func build(t *testing.T, dir string, l Lane, sp SpawnFacts, b Build) Records {
	t.Helper()
	r, err := BuildRecord(RecordInput{StateDir: dir, Lane: l, Spawn: sp, Build: b, ObservedAt: exampleObserved})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

const goldenPublishable = `{"base":{"commit":"1111111111111111111111111111111111111111"},"draft":true,"handoffSha256":"773d96f1d84fc0719de8935dcbea14f3fc62e00f5807ceb730fe50ef61e56915","head":{"branch":"lt/docs","commit":"2222222222222222222222222222222222222222","onSpawnedBranch":true},"lane":"docs","loop":"example-coordinator","looptender":{"commit":"3333333333333333333333333333333333333333","version":"0.5.0-example"},"nullReasons":{"pullRequest":"no_structured_source","repository.url":"not_allow_listed","route.model":"not_recorded_at_spawn"},"observedAt":"2030-01-02T04:06:00Z","outcome":{"outcome":"complete","state":"settled"},"pullRequest":null,"recordVersion":"looptender-lane-record-draft-1","reportSha256":"f67311bb46890aceee19d8a67d5984d5b131b321e74c0fdfddbdff98bea2cffd","repository":{"url":null,"urlSha256":"1df235a9e4e33e854a92e0fa31904d13721fa1970b37a530fda8d13abfc848ab"},"route":{"model":null,"provider":"claude-code"},"settledAt":"2030-01-02T04:05:06Z","startedAt":"2030-01-02T03:04:05Z"}`

const goldenSha256 = "4e81e8a27688705e1b6a2befeaed606002dd8945393341410e023482f49a4a82"

func hexSum(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestLaneRecordGoldenBytes(t *testing.T) {
	dir, l, sp, _ := recordFixture(t)
	r := build(t, dir, l, sp, exampleBuild)
	if string(r.Publishable) != goldenPublishable {
		t.Fatalf("publishable bytes changed:\n got %s\nwant %s", r.Publishable, goldenPublishable)
	}
	if got := hexSum(r.Publishable); got != goldenSha256 {
		t.Fatalf("digest %s", got)
	}
	again := build(t, dir, l, sp, exampleBuild)
	if !bytes.Equal(again.Publishable, r.Publishable) || !bytes.Equal(again.Local, r.Local) {
		t.Fatal("the same lane gave different bytes")
	}
	wantLocal := strings.TrimSuffix(goldenPublishable, "}") + `,"local":{"baseRef":"origin/main","observedBranch":"lt/docs","repositoryUrl":"https://git.example.com/example/app.git","routeId":"rocinante-personal","worktree":` + jsonString(l.Worktree) + `}}`
	var b map[string]any
	json.Unmarshal([]byte(wantLocal), &b)
	cb, _ := Canonical(b)
	if !bytes.Equal(r.Local, cb) {
		t.Fatalf("local bytes:\n got %s\nwant %s", r.Local, cb)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestCanonicalFollowsRFC8785(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{
		{map[string]any{"b": 1, "a": "x", "A": true}, `{"A":true,"a":"x","b":1}`},
		{map[string]any{"\u20ac": 1, "\r": 2, "\U0001F600": 3, "\u00f6": 4, "1": 5}, "{\"\\r\":2,\"1\":5,\"\u00f6\":4,\"\u20ac\":1,\"\U0001F600\":3}"},
		{map[string]any{"\uFB01": 1, "\U0001F600": 2}, "{\"\U0001F600\":2,\"\uFB01\":1}"},
		{"<&>\u2028\u0001\u001f\"\\\b\f\n\r\t", "\"<&>\u2028\\u0001\\u001f\\\"\\\\\\b\\f\\n\\r\\t\""},
		{[]any{nil, false, json.Number("42"), int64(-7)}, `[null,false,42,-7]`},
	} {
		got, err := Canonical(c.in)
		if err != nil || string(got) != c.want {
			t.Errorf("Canonical(%#v) = %s, %v; want %s", c.in, got, err, c.want)
		}
	}
	for _, bad := range []any{1.5, json.Number("1.0"), json.Number("01"), "\xff", int64(1) << 60, struct{}{}} {
		if _, err := Canonical(bad); err == nil {
			t.Errorf("Canonical(%#v) accepted", bad)
		}
	}
}

func reasonsOf(t *testing.T, b []byte) (map[string]any, map[string]string) {
	t.Helper()
	var r map[string]any
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for k, v := range r["nullReasons"].(map[string]any) {
		out[k] = v.(string)
	}
	return r, out
}

func valueAt(r map[string]any, path string) (any, bool) {
	var cur any = r
	for _, p := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[p]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

type nullFixture struct {
	dir string
	l   *Lane
	sp  *SpawnFacts
	g   gitFixture
	b   *Build
}

func TestEveryUnknownIsNullWithAReason(t *testing.T) {
	head := func(r string) map[string]string {
		return map[string]string{"head.commit": r, "head.onSpawnedBranch": r}
	}
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, f nullFixture)
		want  map[string]string
	}{
		{"worktree gone", func(t *testing.T, f nullFixture) { os.RemoveAll(f.l.Worktree) }, head(ReasonWorktreeMissing)},
		{"git link pointed elsewhere", func(t *testing.T, f nullFixture) {
			os.WriteFile(filepath.Join(f.l.Worktree, ".git"), []byte("gitdir: "+filepath.Join(f.dir, "elsewhere", ".git")+"\n"), 0o600)
		}, head(ReasonGitLinkChanged)},
		{"git link replaced by a repository", func(t *testing.T, f nullFixture) {
			os.Remove(filepath.Join(f.l.Worktree, ".git"))
			os.MkdirAll(filepath.Join(f.l.Worktree, ".git"), 0o700)
		}, head(ReasonGitLinkChanged)},
		{"git link is a symlink", func(t *testing.T, f nullFixture) {
			os.Remove(filepath.Join(f.l.Worktree, ".git"))
			os.WriteFile(filepath.Join(f.dir, "link-target"), []byte("gitdir: "+f.g.gitDir+"\n"), 0o600)
			os.Symlink(filepath.Join(f.dir, "link-target"), filepath.Join(f.l.Worktree, ".git"))
		}, head(ReasonGitLinkChanged)},
		{"HEAD is a symlink", func(t *testing.T, f nullFixture) {
			os.WriteFile(filepath.Join(f.dir, "elsewhere-head"), []byte("ref: refs/heads/lt/docs\n"), 0o600)
			os.Remove(filepath.Join(f.g.gitDir, "HEAD"))
			os.Symlink(filepath.Join(f.dir, "elsewhere-head"), filepath.Join(f.g.gitDir, "HEAD"))
		}, head(ReasonRefUnreadable)},
		{"HEAD names a ref outside heads", func(t *testing.T, f nullFixture) { f.g.setHead(t, "ref: refs/remotes/origin/main\n") }, head(ReasonRefUnreadable)},
		{"HEAD climbs out", func(t *testing.T, f nullFixture) { f.g.setHead(t, "ref: refs/heads/../../config\n") }, head(ReasonRefUnreadable)},
		{"HEAD climbs out to a commit id", func(t *testing.T, f nullFixture) {
			os.WriteFile(filepath.Join(f.dir, "outside"), []byte(exampleHead+"\n"), 0o600)
			f.g.setHead(t, "ref: refs/heads/../../../../outside\n")
		}, head(ReasonRefUnreadable)},
		{"HEAD names a hidden branch component", func(t *testing.T, f nullFixture) {
			f.g.setRef(t, "refs/heads/.hidden", exampleHead)
			f.g.setHead(t, "ref: refs/heads/.hidden\n")
		}, head(ReasonRefUnreadable)},
		{"HEAD names a lock file", func(t *testing.T, f nullFixture) {
			f.g.setRef(t, "refs/heads/lt/docs.lock", exampleHead)
			f.g.setHead(t, "ref: refs/heads/lt/docs.lock\n")
		}, head(ReasonRefUnreadable)},
		{"spawned branch not UTF-8", func(t *testing.T, f nullFixture) { f.l.Branch = "lt/\xff" }, map[string]string{"head.branch": ReasonBranchNotPublished, "head.onSpawnedBranch": ""}},
		{"spawned branch with a space", func(t *testing.T, f nullFixture) { f.l.Branch = "lt/Users example" }, map[string]string{"head.branch": ReasonBranchNotPublished, "head.onSpawnedBranch": ""}},
		{"branch ref missing", func(t *testing.T, f nullFixture) { os.Remove(filepath.Join(f.g.common, "refs", "heads", "lt", "docs")) }, head(ReasonRefUnreadable)},
		{"branch ref not a commit id", func(t *testing.T, f nullFixture) { f.g.setRef(t, "refs/heads/lt/docs", "ref: refs/heads/main") }, head(ReasonRefUnreadable)},
		{"detached", func(t *testing.T, f nullFixture) { f.g.setHead(t, exampleHead+"\n") }, map[string]string{"head.onSpawnedBranch": ReasonDetachedHead}},
		{"spawned before records", func(t *testing.T, f nullFixture) { *f.sp = SpawnFacts{} },
			map[string]string{"head.commit": ReasonNotRecordedAtSpawn, "head.onSpawnedBranch": ReasonNotRecordedAtSpawn, "base.commit": ReasonNotRecordedAtSpawn, "repository.urlSha256": ReasonNotRecordedAtSpawn, "repository.url": ReasonNotRecordedAtSpawn}},
		{"base unreadable at spawn", func(t *testing.T, f nullFixture) { f.sp.BaseCommit, f.sp.BaseReason = "", ReasonRefUnreadable }, map[string]string{"base.commit": ReasonRefUnreadable}},
		{"no origin", func(t *testing.T, f nullFixture) {
			f.sp.RemoteURL, f.sp.RemoteSha256, f.sp.RemoteReason = "", "", ReasonNoOriginRemote
		}, map[string]string{"repository.urlSha256": ReasonNoOriginRemote, "repository.url": ReasonNoOriginRemote}},
		{"local path remote", func(t *testing.T, f nullFixture) {
			f.sp.RemoteURL, f.sp.RemoteSha256, f.sp.RemoteReason = "/private/example/app", "", ReasonLocalPathRemote
		}, map[string]string{"repository.urlSha256": ReasonLocalPathRemote, "repository.url": ReasonLocalPathRemote}},
		{"no handoff", func(t *testing.T, f nullFixture) { os.Remove(HandoffPath(f.dir, "docs")) }, map[string]string{"handoffSha256": ReasonNoHandoffFile}},
		{"handoff is a link", func(t *testing.T, f nullFixture) {
			os.Remove(HandoffPath(f.dir, "docs"))
			os.Symlink(filepath.Join(f.dir, "elsewhere"), HandoffPath(f.dir, "docs"))
		}, map[string]string{"handoffSha256": ReasonNotRegularFile}},
		{"report too large", func(t *testing.T, f nullFixture) {
			os.WriteFile(filepath.Join(OutDir(f.dir, "docs"), ReportName), bytes.Repeat([]byte("x"), 65), 0o600)
		}, map[string]string{"reportSha256": ReasonTooLarge}},
		{"no report", func(t *testing.T, f nullFixture) { os.Remove(filepath.Join(OutDir(f.dir, "docs"), ReportName)) }, map[string]string{"reportSha256": ReasonNoReportFile}},
		{"build not stamped", func(t *testing.T, f nullFixture) { f.b.Commit, f.b.Reason = "", ReasonBuildNotStamped }, map[string]string{"looptender.commit": ReasonBuildNotStamped}},
		{"build modified", func(t *testing.T, f nullFixture) { f.b.Commit, f.b.Reason = "", ReasonBuildModified }, map[string]string{"looptender.commit": ReasonBuildModified}},
		{"settle time missing", func(t *testing.T, f nullFixture) { f.l.SettledAt = nil }, map[string]string{"settledAt": ReasonNotRecorded}},
		{"error without class", func(t *testing.T, f nullFixture) { f.l.State, f.l.Outcome, f.l.ErrorClass = Errored, "", "" }, map[string]string{"outcome.errorClass": ReasonNotRecorded}},
	} {
		t.Run(c.name, func(t *testing.T) {
			defer func(n int64) { maxDigestFileBytes = n }(maxDigestFileBytes)
			maxDigestFileBytes = 64
			dir, l, sp, g := recordFixture(t)
			b := exampleBuild
			c.setup(t, nullFixture{dir, &l, &sp, g, &b})
			rec := build(t, dir, l, sp, b)
			r, reasons := reasonsOf(t, rec.Publishable)
			want := map[string]string{"pullRequest": ReasonNoStructuredSource, "route.model": ReasonNotRecordedAtSpawn, "repository.url": ReasonNotAllowListed}
			for k, v := range c.want {
				if v == "" {
					delete(want, k)
					continue
				}
				want[k] = v
			}
			if len(reasons) != len(want) {
				t.Errorf("reasons %v, want %v", reasons, want)
			}
			for field, why := range want {
				if reasons[field] != why {
					t.Errorf("%s: reason %q, want %q", field, reasons[field], why)
				}
				if v, ok := valueAt(r, field); !ok || v != nil {
					t.Errorf("%s: value %v present %v, want null", field, v, ok)
				}
			}
			for field := range reasons {
				if v, ok := valueAt(r, field); !ok || v != nil {
					t.Errorf("reason for %s, whose value is %v", field, v)
				}
			}
		})
	}
}

func TestHeadIsReadFromFilesLooptenderRecorded(t *testing.T) {
	dir, l, sp, g := recordFixture(t)
	os.Remove(filepath.Join(g.common, "refs", "heads", "lt", "docs"))
	os.WriteFile(filepath.Join(g.common, "packed-refs"), []byte("# pack-refs with: peeled fully-peeled sorted\n"+exampleBase+" refs/heads/main\n"+exampleHead+" refs/heads/lt/docs\n^"+exampleBase+"\n"), 0o600)
	r, reasons := reasonsOf(t, build(t, dir, l, sp, exampleBuild).Publishable)
	if v, _ := valueAt(r, "head.commit"); v != exampleHead || reasons["head.commit"] != "" {
		t.Fatalf("packed ref: %v %v", v, reasons)
	}
	g.setHead(t, "ref: refs/heads/ghp_EXAMPLEtoken/Users/example-person\n")
	g.setRef(t, "refs/heads/ghp_EXAMPLEtoken/Users/example-person", "4444444444444444444444444444444444444444")
	rec := build(t, dir, l, sp, exampleBuild)
	r, _ = reasonsOf(t, rec.Publishable)
	if v, _ := valueAt(r, "head.onSpawnedBranch"); v != false {
		t.Errorf("onSpawnedBranch %v", v)
	}
	if v, _ := valueAt(r, "head.branch"); v != "lt/docs" {
		t.Errorf("published branch %v, want the spawned branch", v)
	}
	if bytes.Contains(rec.Publishable, []byte("ghp_EXAMPLEtoken")) || !bytes.Contains(rec.Local, []byte(`"observedBranch":"ghp_EXAMPLEtoken/Users/example-person"`)) {
		t.Errorf("observed branch: publishable %s\nlocal %s", rec.Publishable, rec.Local)
	}
}

var publishableShape = map[string][]string{
	"":            {"base", "draft", "handoffSha256", "head", "lane", "loop", "looptender", "nullReasons", "observedAt", "outcome", "pullRequest", "recordVersion", "reportSha256", "repository", "route", "settledAt", "startedAt"},
	"base":        {"commit"},
	"head":        {"branch", "commit", "onSpawnedBranch"},
	"looptender":  {"commit", "version"},
	"repository":  {"url", "urlSha256"},
	"route":       {"model", "provider"},
	"outcome":     {"outcome", "state"},
	"nullReasons": {"pullRequest", "repository.url", "route.model"},
}

func keysOf(m map[string]any) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return k
}

func TestPublishableFormLeavesOutPrivateFacts(t *testing.T) {
	dir, l, sp, _ := recordFixture(t)
	rec := build(t, dir, l, sp, exampleBuild)
	pub := string(rec.Publishable)
	for _, private := range []string{"rocinante", "example-user", "example-token", "access_token", "git.example.com", "/private/example", dir, l.Worktree, "Fictional brief", "Fictional report", "declaredBy", "local", "origin/main"} {
		if strings.Contains(pub, private) {
			t.Errorf("publishable form holds %q:\n%s", private, pub)
		}
	}
	if strings.Count(pub, "/") != strings.Count(pub, "lt/docs") {
		t.Errorf("publishable form holds a path:\n%s", pub)
	}
	var r map[string]any
	json.Unmarshal(rec.Publishable, &r)
	for at, want := range publishableShape {
		m := r
		if at != "" {
			m, _ = r[at].(map[string]any)
		}
		if got := strings.Join(keysOf(m), ","); got != strings.Join(want, ",") {
			t.Errorf("publishable %q members %s, want %s", at, got, strings.Join(want, ","))
		}
	}
	local := string(rec.Local)
	for _, want := range []string{"rocinante-personal", l.Worktree, "https://git.example.com/example/app.git"} {
		if !strings.Contains(local, jsonString(want)) {
			t.Errorf("local form lacks %q", want)
		}
	}
	for _, secret := range []string{"example-token", "example-user", "access_token", "frag", "Fictional brief"} {
		if strings.Contains(local, secret) {
			t.Errorf("local form holds %q", secret)
		}
	}
}

func TestRemoteURLKeepsNoCredentials(t *testing.T) {
	for in, want := range map[string][2]string{
		"https://example-user:example-token@git.example.com/example/app.git": {"https://git.example.com/example/app.git", ""},
		"https://git.example.com/example/app.git?access_token=example#x":     {"https://git.example.com/example/app.git", ""},
		"ssh://git@git.example.com/example/app.git":                          {"ssh://git.example.com/example/app.git", ""},
		"git@git.example.com:example/app.git":                                {"git.example.com:example/app.git", ""},
		"example-user:example-token@git.example.com:example/app.git":         {"git.example.com:example/app.git", ""},
		"https://u:p%zz@git.example.com/x.git":                               {"", ReasonRemoteUnparsable},
		"https://u:tok@git.example.com:notaport/x":                           {"", ReasonRemoteUnparsable},
		"https://u:tok6 @git.example.com/x":                                  {"", ReasonRemoteUnparsable},
		"file:///private/example/app":                                        {"/private/example/app", ReasonLocalPathRemote},
		"/private/example/app":                                               {"/private/example/app", ReasonLocalPathRemote},
		"../example/app":                                                     {"../example/app", ReasonLocalPathRemote},
	} {
		got, digest, reason := sanitizeRemote(in)
		if got != want[0] || reason != want[1] || (reason == "") != (digest != "") {
			t.Errorf("%s: %q %q %q, want %q %q", in, got, digest, reason, want[0], want[1])
		}
		for _, secret := range []string{"example-token", "tok", "access_token", "%zz"} {
			if strings.Contains(got, secret) {
				t.Errorf("%s: kept %q", in, secret)
			}
		}
	}
}

func writeLanes(t *testing.T, dir string, lanes ...Lane) {
	t.Helper()
	if err := update(dir, func(f *File) (bool, error) { f.Lanes = lanes; return true, nil }); err != nil {
		t.Fatal(err)
	}
}

func writeSpawn(t *testing.T, dir string, sp SpawnFacts) {
	t.Helper()
	d, err := recordsDirFor(dir, "docs")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(sp)
	if err := createRecordFile(d, spawnFactsName, b, 0o400); err != nil {
		t.Fatal(err)
	}
}

func noRoutes(string) (config.Agent, bool) { return config.Agent{}, false }

func settleOnce(t *testing.T, ctx context.Context, dir string, write bool) Summary {
	t.Helper()
	s, err := Settle(ctx, dir, noRoutes, exampleObserved, write)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRecordsAreWrittenByAWritingCheckOnlyAndNeverRewritten(t *testing.T) {
	dir, l, sp, g := recordFixture(t)
	writeLanes(t, dir, l)
	writeSpawn(t, dir, sp)
	if s := settleOnce(t, context.Background(), dir, false); len(s.Records) != 0 {
		t.Fatalf("a dry run built records: %v", s.Records)
	}
	if entries, _ := os.ReadDir(RecordsDir(dir, "docs")); len(entries) != 1 {
		t.Fatalf("a dry run wrote %d files", len(entries))
	}
	s := settleOnce(t, context.Background(), dir, true)
	first, ok := s.Records["docs"]
	if !ok {
		t.Fatalf("no record kept in memory: %+v", s)
	}
	for name, want := range map[string][]byte{RecordName: first.Publishable, LocalRecordName: first.Local} {
		p := filepath.Join(RecordsDir(dir, "docs"), name)
		got, _ := os.ReadFile(p)
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from the bytes kept in memory", name)
		}
		if fi, _ := os.Stat(p); fi.Mode().Perm()&0o222 != 0 {
			t.Errorf("%s is writable: %v", name, fi.Mode())
		}
	}
	g.setRef(t, "refs/heads/lt/docs", "4444444444444444444444444444444444444444")
	if s := settleOnce(t, context.Background(), dir, true); len(s.Records) != 0 {
		t.Fatalf("a later check wrote again: %v", s.Records)
	}
	if err := WriteRecord(dir, "docs", build(t, dir, l, sp, exampleBuild)); !errors.Is(err, ErrRecordExists) {
		t.Fatalf("second write: %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(RecordsDir(dir, "docs"), RecordName))
	if !bytes.Equal(got, first.Publishable) {
		t.Error("the record was rewritten")
	}
	if st := RecordStatus(dir, "docs"); !st.Written || st.Head != exampleHead {
		t.Errorf("status %+v", st)
	}
	entries, _ := os.ReadDir(RecordsDir(dir, "docs"))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") || e.Name() == recordFailedName {
			t.Errorf("left behind %s", e.Name())
		}
	}
}

func TestRecordsLiveOutsideTheLaneFolderAndRefuseWhatIsPlanted(t *testing.T) {
	dir, l, sp, _ := recordFixture(t)
	writeLanes(t, dir, l)
	writeSpawn(t, dir, sp)
	forged := []byte(`{"head":{"commit":"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"}}`)
	os.WriteFile(filepath.Join(LaneDir(dir, "docs"), RecordName), forged, 0o600)
	os.WriteFile(filepath.Join(LaneDir(dir, "docs"), recordFailedName), []byte(WriteFailed+"\n"), 0o600)
	settleOnce(t, context.Background(), dir, true)
	if st := RecordStatus(dir, "docs"); !st.Written || st.Head != exampleHead {
		t.Fatalf("a file in the lane folder counted: %+v", st)
	}
	if got := FindByCommit(dir, File{Lanes: []Lane{l}}, "eeeeeee"); len(got) != 0 {
		t.Fatalf("found the forged commit: %+v", got)
	}
	if strings.HasPrefix(RecordsDir(dir, "docs"), LaneDir(dir, "docs")+string(filepath.Separator)) || strings.HasPrefix(l.Worktree, RecordsDir(dir, "docs")) {
		t.Fatal("records sit inside the lane folder")
	}

	dir2, l2, sp2, _ := recordFixture(t)
	writeLanes(t, dir2, l2)
	writeSpawn(t, dir2, sp2)
	os.Symlink(filepath.Join(dir2, "elsewhere.json"), filepath.Join(RecordsDir(dir2, "docs"), RecordName))
	if s := settleOnce(t, context.Background(), dir2, true); len(s.Records) != 0 {
		t.Fatalf("wrote through a planted symlink: %v", s.Records)
	}
	if st := RecordStatus(dir2, "docs"); st.Written || st.Reason != WriteNotRegular {
		t.Fatalf("symlink status %+v", st)
	}
	if _, err := os.Lstat(filepath.Join(dir2, "elsewhere.json")); !os.IsNotExist(err) {
		t.Fatalf("followed the symlink: %v", err)
	}

	dir3, l3, sp3, _ := recordFixture(t)
	writeLanes(t, dir3, l3)
	writeSpawn(t, dir3, sp3)
	os.WriteFile(filepath.Join(RecordsDir(dir3, "docs"), LocalRecordName), forged, 0o600)
	settleOnce(t, context.Background(), dir3, true)
	if st := RecordStatus(dir3, "docs"); st.Written || st.Reason != WriteLocalFailed {
		t.Fatalf("a planted local form was accepted: %+v", st)
	}
}

func TestACheckOutOfTimeWritesNothing(t *testing.T) {
	dir, l, sp, _ := recordFixture(t)
	writeLanes(t, dir, l)
	writeSpawn(t, dir, sp)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if s := settleOnce(t, ctx, dir, true); len(s.Records) != 0 {
		t.Fatalf("a cancelled check wrote %v", s.Records)
	}
	prev := recordBudget
	recordBudget = 0
	s := settleOnce(t, context.Background(), dir, true)
	recordBudget = prev
	if len(s.Records) != 0 {
		t.Fatalf("a spent budget wrote %v", s.Records)
	}
	if st := RecordStatus(dir, "docs"); st.Written || st.Reason != WritePending {
		t.Fatalf("status %+v", st)
	}
	prevBuild := recordBuild
	recordBudget, recordBuild = 20*time.Millisecond, func() Build { time.Sleep(60 * time.Millisecond); return exampleBuild }
	s = settleOnce(t, context.Background(), dir, true)
	recordBudget, recordBuild = prev, prevBuild
	if len(s.Records) != 0 {
		t.Fatalf("a budget spent while building wrote %v", s.Records)
	}
	if st := RecordStatus(dir, "docs"); st.Written || st.Reason != WritePending {
		t.Fatalf("status after a slow build %+v", st)
	}
	if s := settleOnce(t, context.Background(), dir, true); len(s.Records) != 1 {
		t.Fatalf("the next check did not write: %v", s.Records)
	}
}

func TestARunningLaneGetsNoRecord(t *testing.T) {
	dir, l, sp, _ := recordFixture(t)
	l.State, l.Outcome, l.SettledAt = Running, "", nil
	writeLanes(t, dir, l)
	writeSpawn(t, dir, sp)
	if s := settleOnce(t, context.Background(), dir, true); len(s.Records) != 0 || s.Running != 1 {
		t.Fatalf("summary %+v", s)
	}
	if st := RecordStatus(dir, "docs"); st.Written || st.Reason != WritePending {
		t.Fatalf("status %+v", st)
	}
}

func TestAPublishableRecordWithoutItsLocalFormIsNotWritten(t *testing.T) {
	dir, l, sp, _ := recordFixture(t)
	writeLanes(t, dir, l)
	writeSpawn(t, dir, sp)
	os.WriteFile(filepath.Join(RecordsDir(dir, "docs"), RecordName), []byte(goldenPublishable), 0o400)
	st := RecordStatus(dir, "docs")
	if st.Written || st.Reason != WriteLocalFailed {
		t.Fatalf("status %+v", st)
	}
	if s := settleOnce(t, context.Background(), dir, true); len(s.Records) != 0 {
		t.Fatalf("wrote %v", s.Records)
	}
	if got := FindByCommit(dir, File{Lanes: []Lane{l}}, exampleHead); len(got) != 0 {
		t.Fatalf("found %+v", got)
	}
}

func TestFindByCommit(t *testing.T) {
	dir, l, sp, g := recordFixture(t)
	writeLanes(t, dir, l)
	writeSpawn(t, dir, sp)
	settleOnce(t, context.Background(), dir, true)
	other := l
	other.ID = "tests"
	g.setRef(t, "refs/heads/lt/docs", "abcdef2222222789abcdef0123456789abcdef01")
	if err := WriteRecord(dir, "tests", build(t, dir, other, sp, exampleBuild)); err != nil {
		t.Fatal(err)
	}
	f := File{Lanes: []Lane{l, other, {ID: "pending", State: Running}}}
	r, _ := ReadRecord(dir, "docs", true)
	for prefix, want := range map[string]string{exampleHead: "docs", "2222222": "docs", "ABCDEF2": "tests", "abcdef2222222789abcdef0123456789abcdef01": "tests", "1111111": "", "2222222789": ""} {
		got := FindByCommit(dir, f, prefix)
		switch {
		case want == "" && len(got) != 0:
			t.Errorf("%s: found %+v", prefix, got)
		case want != "" && (len(got) != 1 || got[0].Lane != want):
			t.Errorf("%s: found %+v, want %s", prefix, got, want)
		}
	}
	if got := FindByCommit(dir, f, "2222222"); len(got) == 1 && got[0].RecordSha256 != hexSum(r) {
		t.Errorf("record digest %s", got[0].RecordSha256)
	}
	for _, bad := range []string{"", "222222", "zzzzzzz", strings.Repeat("a", 65)} {
		if ValidCommitPrefix(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestAFailedRecordWriteIsReportedAndChangesNothingElse(t *testing.T) {
	for _, c := range []struct {
		failOn, want string
	}{{RecordName, WriteFailed}, {LocalRecordName, WriteLocalFailed}} {
		dir, l, sp, _ := recordFixture(t)
		writeLanes(t, dir, l)
		writeSpawn(t, dir, sp)
		prev := createRecordFile
		createRecordFile = func(d, name string, b []byte, perm os.FileMode) error {
			if name == c.failOn {
				return errors.New("no space left on the fictional device")
			}
			return prev(d, name, b, perm)
		}
		s := settleOnce(t, context.Background(), dir, true)
		createRecordFile = prev
		if len(s.Records) != 0 || len(s.Unannounced) != 1 || s.Unannounced[0].Outcome != "complete" {
			t.Fatalf("%s: summary %+v", c.failOn, s)
		}
		st := RecordStatus(dir, "docs")
		if st.Written || st.Reason != c.want {
			t.Fatalf("%s: status %+v", c.failOn, st)
		}
		if got := DescribeRecordState(st, true); got != "record: not written ("+WriteReasonText[c.want]+")" {
			t.Errorf("line %q", got)
		}
		if s := settleOnce(t, context.Background(), dir, true); len(s.Records) != 0 {
			t.Errorf("%s: a failed record was retried", c.failOn)
		}
	}
	if got := DescribeRecordState(RecordState{Reason: WritePending}, false); got != "record: written when the lane settles" {
		t.Errorf("running line %q", got)
	}
	dir, l, _, _ := recordFixture(t)
	writeLanes(t, dir, l)
	if s := settleOnce(t, context.Background(), dir, true); len(s.Records) != 0 {
		t.Fatalf("a lane spawned before records got one: %v", s.Records)
	}
	if st := RecordStatus(dir, "docs"); st.Reason != WriteBeforeRecords {
		t.Fatalf("status %+v", st)
	}
}

func TestAnObservedBranchThatIsNotUTF8IsLeftOut(t *testing.T) {
	dir, l, sp, g := recordFixture(t)
	os.WriteFile(filepath.Join(g.common, "packed-refs"), []byte(exampleHead+" refs/heads/lt/\xff\n"), 0o600)
	g.setHead(t, "ref: refs/heads/lt/\xff\n")
	rec := build(t, dir, l, sp, exampleBuild)
	r, _ := reasonsOf(t, rec.Publishable)
	if v, _ := valueAt(r, "head.commit"); v != exampleHead {
		t.Fatalf("head %v", v)
	}
	if v, _ := valueAt(r, "head.onSpawnedBranch"); v != false {
		t.Errorf("onSpawnedBranch %v", v)
	}
	if bytes.Contains(rec.Local, []byte("observedBranch")) {
		t.Errorf("local %s", rec.Local)
	}
}

func TestPlantedSpawnFactsAreNotAdopted(t *testing.T) {
	dir, l, sp, _ := recordFixture(t)
	l.State, l.Outcome, l.SettledAt = Running, "", nil
	planted := sp
	planted.BaseCommit = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	writeSpawn(t, dir, planted)
	if err := RecordSpawnFacts(context.Background(), dir, l); !errors.Is(err, ErrRecordExists) {
		t.Fatalf("spawn facts over a planted file: %v", err)
	}
	if st := RecordStatus(dir, "docs"); st.Written || st.Reason != WriteSpawnFactsFailed {
		t.Fatalf("status %+v", st)
	}
	l.State, l.Outcome = Settled, "complete"
	settled := exampleObserved
	l.SettledAt = &settled
	writeLanes(t, dir, l)
	if s := settleOnce(t, context.Background(), dir, true); len(s.Records) != 0 {
		t.Fatalf("recorded from planted spawn facts: %s", s.Records["docs"].Publishable)
	}
	if got := DescribeRecordState(RecordStatus(dir, "docs"), true); got != "record: not written (the facts known at spawn could not be saved)" {
		t.Errorf("line %q", got)
	}
}

func TestPublishableBranchNames(t *testing.T) {
	for name, ok := range map[string]bool{
		"lt/docs": true, "cb/lane-record": true, "release/v0.5.0": true, "a_b": true,
		"": false, "-x": false, "lt/../x": false, "lt/.hidden": false, "lt/docs.lock": false, "lt/x y": false,
		"lt/\xff": false, "lt//x": false, "lt/x/": false, "lt/x.": false, "lt/~x": false, "lt/x:y": false, "lt/x@{1}": false,
		strings.Repeat("a", 101): false,
	} {
		if PublishableBranch(name) != ok {
			t.Errorf("%q: %v", name, !ok)
		}
	}
}

func TestSpawnRefusesABranchNameThatCannotBePublished(t *testing.T) {
	for _, branch := range []string{"lt/Users example", "lt/\xff", "lt/../main", "lt/docs.lock"} {
		dir := t.TempDir()
		Enable(dir, 1, 10, "claude-code")
		f := &fakeSpawn{}
		r := spawnRequest(t, dir, "docs")
		r.Branch = branch
		if _, err := Spawn(context.Background(), r, f.deps(exampleObserved)); err == nil || !strings.Contains(err.Error(), "--branch") {
			t.Errorf("%q: %v", branch, err)
		}
		rec, _, _ := Load(dir)
		if len(rec.Lanes) != 0 || len(f.gitCalls) != 0 || len(f.started) != 0 {
			t.Errorf("%q: recorded %+v, git %d, started %d", branch, rec.Lanes, len(f.gitCalls), len(f.started))
		}
	}
}

func TestAnyFailureNoteMeansNotWritten(t *testing.T) {
	for name, plant := range map[string]func(p string){
		"unknown code": func(p string) { os.WriteFile(p, []byte("x\n"), 0o600) },
		"pending code": func(p string) { os.WriteFile(p, []byte(WritePending+"\n"), 0o600) },
		"too long":     func(p string) { os.WriteFile(p, bytes.Repeat([]byte("x"), 200), 0o600) },
		"a symlink":    func(p string) { os.Symlink(filepath.Join(filepath.Dir(p), "elsewhere"), p) },
		"a folder":     func(p string) { os.Mkdir(p, 0o700) },
	} {
		dir, l, sp, _ := recordFixture(t)
		writeLanes(t, dir, l)
		planted := sp
		planted.BaseCommit = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
		writeSpawn(t, dir, planted)
		plant(filepath.Join(RecordsDir(dir, "docs"), recordFailedName))
		if s := settleOnce(t, context.Background(), dir, true); len(s.Records) != 0 {
			t.Errorf("%s: recorded %s", name, s.Records["docs"].Publishable)
		}
		if st := RecordStatus(dir, "docs"); st.Written || st.Reason != WriteFailureNoted {
			t.Errorf("%s: status %+v", name, st)
		}
	}
}
