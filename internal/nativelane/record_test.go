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
)

const (
	exampleHead = "2222222222222222222222222222222222222222"
	exampleBase = "1111111111111111111111111111111111111111"
	exampleTool = "3333333333333333333333333333333333333333"
)

type fakeGit struct {
	head, branch, reflog, remote string
	headErr, branchErr, logErr   bool
	remoteCode                   int
}

func goodGit() *fakeGit {
	return &fakeGit{head: exampleHead, branch: "lt/docs", reflog: exampleHead + "\x00commit: example change\n" + exampleBase + "\x00branch: Created from origin/main",
		remote: "https://example-user:example-token@git.example.com/example/app.git"}
}

func (g *fakeGit) read(_ context.Context, _ string, args ...string) (string, int, error) {
	fail := errors.New("exit status 128")
	switch args[0] {
	case "rev-parse":
		if g.headErr {
			return "", 128, fail
		}
		return g.head, 0, nil
	case "symbolic-ref":
		if g.branchErr {
			return "", 1, errors.New("exit status 1")
		}
		return g.branch, 0, nil
	case "log":
		if g.logErr {
			return "", 128, fail
		}
		return g.reflog, 0, nil
	case "config":
		if g.remoteCode != 0 {
			return "", g.remoteCode, errors.New("exit status")
		}
		return g.remote, 0, nil
	}
	return "", 2, errors.New("unexpected git call")
}

func recordFixture(t *testing.T) (string, Lane) {
	t.Helper()
	dir := t.TempDir()
	wt := filepath.Join(LaneDir(dir, "docs"), "worktree")
	if err := os.MkdirAll(wt, 0o700); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(OutDir(dir, "docs"), 0o700)
	os.WriteFile(HandoffPath(dir, "docs"), []byte(`{"declaredBy":"docs"}`), 0o600)
	os.WriteFile(filepath.Join(OutDir(dir, "docs"), ReportName), []byte("Fictional report.\n"), 0o600)
	os.WriteFile(filepath.Join(LaneDir(dir, "docs"), PromptName), []byte("Fictional brief with a private marker: rocinante-personal\n"), 0o600)
	settled := time.Date(2030, 1, 2, 4, 5, 6, 789, time.UTC)
	return dir, Lane{ID: "docs", Loop: "example-coordinator", Route: "rocinante-personal", Adapter: "claude", Backend: BackendHeadless,
		Repo: "/private/example/app", Base: "origin/main", Branch: "lt/docs", Worktree: wt,
		SpawnedAt: time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC), State: Settled, Outcome: "complete", SettledAt: &settled}
}

var exampleBuild = Build{Version: "0.5.0-example", Commit: exampleTool}

const goldenPublishable = `{"base":{"commit":"1111111111111111111111111111111111111111"},"draft":true,"handoffSha256":"773d96f1d84fc0719de8935dcbea14f3fc62e00f5807ceb730fe50ef61e56915","head":{"branch":"lt/docs","commit":"2222222222222222222222222222222222222222"},"lane":"docs","loop":"example-coordinator","looptender":{"commit":"3333333333333333333333333333333333333333","version":"0.5.0-example"},"nullReasons":{"pullRequest":"no_structured_source","repository.url":"not_allow_listed","route.model":"not_recorded_at_spawn"},"outcome":{"outcome":"complete","state":"settled"},"pullRequest":null,"recordVersion":"looptender-lane-record-draft-1","reportSha256":"f67311bb46890aceee19d8a67d5984d5b131b321e74c0fdfddbdff98bea2cffd","repository":{"url":null,"urlSha256":"1df235a9e4e33e854a92e0fa31904d13721fa1970b37a530fda8d13abfc848ab"},"route":{"model":null,"provider":"claude-code"},"settledAt":"2030-01-02T04:05:06Z","startedAt":"2030-01-02T03:04:05Z"}`

const goldenSha256 = "3d810ce26487c5002a550ba6db1444a8304837b17f0ba829cbbc677748c59644"

func hexSum(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestLaneRecordGoldenBytes(t *testing.T) {
	dir, l := recordFixture(t)
	r, err := BuildRecord(context.Background(), RecordInput{StateDir: dir, Lane: l, Git: goodGit().read, Build: exampleBuild})
	if err != nil {
		t.Fatal(err)
	}
	want := goldenPublishable
	if string(r.Publishable) != want {
		t.Fatalf("publishable bytes changed:\n got %s\nwant %s", r.Publishable, want)
	}
	if got := hexSum(string(r.Publishable)); got != goldenSha256 {
		t.Fatalf("digest %s", got)
	}
	again, _ := BuildRecord(context.Background(), RecordInput{StateDir: dir, Lane: l, Git: goodGit().read, Build: exampleBuild})
	if !bytes.Equal(again.Publishable, r.Publishable) || !bytes.Equal(again.Local, r.Local) {
		t.Fatal("the same lane gave different bytes")
	}
	wantLocal := strings.TrimSuffix(want, "}") + `,"local":{"baseRef":"origin/main","branch":"lt/docs","repositoryUrl":"https://git.example.com/example/app.git","routeId":"rocinante-personal","worktree":` + jsonString(l.Worktree) + `}}`
	var a, b map[string]any
	json.Unmarshal(r.Local, &a)
	json.Unmarshal([]byte(wantLocal), &b)
	ca, _ := Canonical(a)
	cb, _ := Canonical(b)
	if !bytes.Equal(r.Local, ca) || !bytes.Equal(ca, cb) {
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

func TestEveryUnknownIsNullWithAReason(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(dir string, l *Lane, g *fakeGit, b *Build)
		want  map[string]string
	}{
		{"worktree gone", func(dir string, l *Lane, g *fakeGit, b *Build) { os.RemoveAll(l.Worktree) },
			map[string]string{"head.commit": ReasonWorktreeMissing, "head.branch": ReasonWorktreeMissing, "base.commit": ReasonWorktreeMissing, "repository.urlSha256": ReasonWorktreeMissing, "repository.url": ReasonWorktreeMissing}},
		{"head unreadable", func(_ string, _ *Lane, g *fakeGit, _ *Build) { g.headErr = true },
			map[string]string{"head.commit": ReasonGitFailed, "head.branch": ReasonGitFailed}},
		{"head not a commit id", func(_ string, _ *Lane, g *fakeGit, _ *Build) { g.head = "not-a-commit" },
			map[string]string{"head.commit": ReasonGitFailed, "head.branch": ReasonGitFailed}},
		{"detached", func(_ string, _ *Lane, g *fakeGit, _ *Build) { g.branchErr = true },
			map[string]string{"head.branch": ReasonDetachedHead}},
		{"no reflog", func(_ string, _ *Lane, g *fakeGit, _ *Build) { g.logErr = true },
			map[string]string{"base.commit": ReasonNoBranchReflog}},
		{"reflog from another base", func(_ string, l *Lane, _ *fakeGit, _ *Build) { l.Base = "origin/release" },
			map[string]string{"base.commit": ReasonBaseNotInReflog}},
		{"no origin", func(_ string, _ *Lane, g *fakeGit, _ *Build) { g.remoteCode = 1 },
			map[string]string{"repository.urlSha256": ReasonNoOriginRemote, "repository.url": ReasonNoOriginRemote}},
		{"remote unreadable", func(_ string, _ *Lane, g *fakeGit, _ *Build) { g.remoteCode = 128 },
			map[string]string{"repository.urlSha256": ReasonGitFailed, "repository.url": ReasonGitFailed}},
		{"no handoff", func(dir string, _ *Lane, _ *fakeGit, _ *Build) { os.Remove(HandoffPath(dir, "docs")) },
			map[string]string{"handoffSha256": ReasonNoHandoffFile}},
		{"handoff is a link", func(dir string, _ *Lane, _ *fakeGit, _ *Build) {
			os.Remove(HandoffPath(dir, "docs"))
			os.Symlink(filepath.Join(dir, "elsewhere"), HandoffPath(dir, "docs"))
		}, map[string]string{"handoffSha256": ReasonNotRegularFile}},
		{"report too large", func(dir string, _ *Lane, _ *fakeGit, _ *Build) {
			os.WriteFile(filepath.Join(OutDir(dir, "docs"), ReportName), bytes.Repeat([]byte("x"), 65), 0o600)
		}, map[string]string{"reportSha256": ReasonTooLarge}},
		{"no report", func(dir string, _ *Lane, _ *fakeGit, _ *Build) {
			os.Remove(filepath.Join(OutDir(dir, "docs"), ReportName))
		},
			map[string]string{"reportSha256": ReasonNoReportFile}},
		{"build not stamped", func(_ string, _ *Lane, _ *fakeGit, b *Build) { b.Commit, b.Reason = "", ReasonBuildNotStamped },
			map[string]string{"looptender.commit": ReasonBuildNotStamped}},
		{"build modified", func(_ string, _ *Lane, _ *fakeGit, b *Build) { b.Commit, b.Reason = "", ReasonBuildModified },
			map[string]string{"looptender.commit": ReasonBuildModified}},
		{"settle time missing", func(_ string, l *Lane, _ *fakeGit, _ *Build) { l.SettledAt = nil },
			map[string]string{"settledAt": ReasonNotRecorded}},
		{"error without class", func(_ string, l *Lane, _ *fakeGit, _ *Build) { l.State, l.Outcome, l.ErrorClass = Errored, "", "" },
			map[string]string{"outcome.errorClass": ReasonNotRecorded}},
	} {
		t.Run(c.name, func(t *testing.T) {
			defer func(n int64) { maxDigestFileBytes = n }(maxDigestFileBytes)
			maxDigestFileBytes = 64
			dir, l := recordFixture(t)
			g, b := goodGit(), exampleBuild
			c.setup(dir, &l, g, &b)
			rec, err := BuildRecord(context.Background(), RecordInput{StateDir: dir, Lane: l, Git: g.read, Build: b})
			if err != nil {
				t.Fatal(err)
			}
			r, reasons := reasonsOf(t, rec.Publishable)
			base := map[string]string{"pullRequest": ReasonNoStructuredSource, "route.model": ReasonNotRecordedAtSpawn, "repository.url": ReasonNotAllowListed}
			for k, v := range c.want {
				base[k] = v
			}
			if len(reasons) != len(base) {
				t.Errorf("reasons %v, want %v", reasons, base)
			}
			for field, why := range base {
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

var publishableShape = map[string][]string{
	"":            {"base", "draft", "handoffSha256", "head", "lane", "loop", "looptender", "nullReasons", "outcome", "pullRequest", "recordVersion", "reportSha256", "repository", "route", "settledAt", "startedAt"},
	"base":        {"commit"},
	"head":        {"branch", "commit"},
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
	dir, l := recordFixture(t)
	rec, err := BuildRecord(context.Background(), RecordInput{StateDir: dir, Lane: l, Git: goodGit().read, Build: exampleBuild})
	if err != nil {
		t.Fatal(err)
	}
	pub := string(rec.Publishable)
	for _, private := range []string{"rocinante", "example-user", "example-token", "git.example.com", "/private/example", dir, l.Worktree, "Fictional brief", "Fictional report", "declaredBy", "local", "origin/main"} {
		if strings.Contains(pub, private) {
			t.Errorf("publishable form holds %q:\n%s", private, pub)
		}
	}
	if strings.Contains(pub, "/") && strings.Count(pub, "/") != strings.Count(pub, "lt/docs") {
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
	for _, secret := range []string{"example-token", "example-user", "Fictional brief"} {
		if strings.Contains(local, secret) {
			t.Errorf("local form holds %q", secret)
		}
	}
}

func TestRemoteURLLosesItsUserinfo(t *testing.T) {
	for in, want := range map[string]string{
		"https://example-user:example-token@git.example.com/example/app.git": "https://git.example.com/example/app.git",
		"ssh://git@git.example.com/example/app.git":                          "ssh://git.example.com/example/app.git",
		"git@git.example.com:example/app.git":                                "git.example.com:example/app.git",
		"/private/example/app":                                               "/private/example/app",
	} {
		if got := withoutUserinfo(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func TestARecordIsWrittenOnceAndNeverRewritten(t *testing.T) {
	dir, l := recordFixture(t)
	first, _ := BuildRecord(context.Background(), RecordInput{StateDir: dir, Lane: l, Git: goodGit().read, Build: exampleBuild})
	if err := WriteRecord(dir, "docs", first); err != nil {
		t.Fatal(err)
	}
	g := goodGit()
	g.head = "4444444444444444444444444444444444444444"
	l.Outcome = "unfinished"
	second, _ := BuildRecord(context.Background(), RecordInput{StateDir: dir, Lane: l, Git: g.read, Build: exampleBuild})
	if err := WriteRecord(dir, "docs", second); !errors.Is(err, ErrRecordExists) {
		t.Fatalf("second write: %v", err)
	}
	recordSettled(context.Background(), dir, l, g.read, exampleBuild)
	for name, want := range map[string][]byte{RecordName: first.Publishable, LocalRecordName: first.Local} {
		p := filepath.Join(LaneDir(dir, "docs"), name)
		got, _ := os.ReadFile(p)
		if !bytes.Equal(got, want) {
			t.Errorf("%s was rewritten", name)
		}
		if fi, _ := os.Stat(p); fi.Mode().Perm()&0o222 != 0 {
			t.Errorf("%s is writable: %v", name, fi.Mode())
		}
	}
	if s := RecordStatus(dir, "docs"); !s.Written || s.Head != exampleHead {
		t.Errorf("status %+v", s)
	}
	entries, _ := os.ReadDir(LaneDir(dir, "docs"))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") || e.Name() == recordFailedName {
			t.Errorf("left behind %s", e.Name())
		}
	}
}

func TestFindByCommit(t *testing.T) {
	dir, l := recordFixture(t)
	r, _ := BuildRecord(context.Background(), RecordInput{StateDir: dir, Lane: l, Git: goodGit().read, Build: exampleBuild})
	WriteRecord(dir, "docs", r)
	other := l
	other.ID, other.Worktree = "tests", filepath.Join(LaneDir(dir, "tests"), "worktree")
	os.MkdirAll(other.Worktree, 0o700)
	g := goodGit()
	g.head = "abcdef0123456789abcdef0123456789abcdef01"
	r2, _ := BuildRecord(context.Background(), RecordInput{StateDir: dir, Lane: other, Git: g.read, Build: exampleBuild})
	WriteRecord(dir, "tests", r2)
	f := File{Lanes: []Lane{l, other, {ID: "pending", State: Running}}}
	sum := sha256.Sum256(r.Publishable)
	for prefix, want := range map[string]string{exampleHead: "docs", "2222222": "docs", "ABCDEF0": "tests", "abcdef0123456789abcdef0123456789abcdef01": "tests", "1111111": ""} {
		got := FindByCommit(dir, f, prefix)
		switch {
		case want == "" && len(got) != 0:
			t.Errorf("%s: found %+v", prefix, got)
		case want != "" && (len(got) != 1 || got[0].Lane != want):
			t.Errorf("%s: found %+v, want %s", prefix, got, want)
		}
	}
	if got := FindByCommit(dir, f, "2222222"); len(got) == 1 && got[0].RecordSha256 != hex.EncodeToString(sum[:]) {
		t.Errorf("record digest %s", got[0].RecordSha256)
	}
	for _, bad := range []string{"", "222222", "zzzzzzz", strings.Repeat("a", 65)} {
		if ValidCommitPrefix(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestAFailedRecordWriteIsReportedAndChangesNothingElse(t *testing.T) {
	dir, l := recordFixture(t)
	prev := createRecordFile
	t.Cleanup(func() { createRecordFile = prev })
	createRecordFile = func(string, string, []byte, os.FileMode) error {
		return errors.New("no space left on the fictional device")
	}
	if s := RecordStatus(dir, "docs"); s.Written || s.Reason != WriteNotFound {
		t.Fatalf("before: %+v", s)
	}
	recordSettled(context.Background(), dir, l, goodGit().read, exampleBuild)
	s := RecordStatus(dir, "docs")
	if s.Written || s.Reason != WriteFailed {
		t.Fatalf("status %+v", s)
	}
	if got := DescribeRecordState(s, true); got != "record: not written (the record file could not be written)" {
		t.Errorf("line %q", got)
	}
	if got := DescribeRecordState(RecordState{}, false); got != "record: written when the lane settles" {
		t.Errorf("running line %q", got)
	}
	if _, err := os.Stat(filepath.Join(LaneDir(dir, "docs"), RecordName)); !os.IsNotExist(err) {
		t.Errorf("record exists: %v", err)
	}
}
