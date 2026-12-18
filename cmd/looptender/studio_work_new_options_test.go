package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func (e *studioWorkTestEnv) get(path, session string) *httptest.ResponseRecorder {
	e.t.Helper()
	host := "127.0.0.1:47777"
	r := httptest.NewRequest(http.MethodGet, "http://"+host+e.handler.state.pagePath()+path, nil)
	r.Host = host
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("Sec-Fetch-Mode", "cors")
	r.Header.Set("Sec-Fetch-Dest", "empty")
	if session != "" {
		r.AddCookie(&http.Cookie{Name: panelCookieName, Value: session})
	}
	w := httptest.NewRecorder()
	e.handler.ServeHTTP(w, r)
	return w
}

func fakeStudioGit(answers map[string]string) studioGitRunner {
	return func(_ context.Context, _ string, args ...string) (string, error) {
		out, ok := answers[strings.Join(args, " ")]
		if !ok {
			return "", errors.New("exit status 1")
		}
		return out, nil
	}
}

const studioRefsArgs = "for-each-ref --format=%(refname:short) --sort=-committerdate refs/remotes/origin refs/heads"

func TestStudioWorkRepoChoice(t *testing.T) {
	repo := t.TempDir()
	cases := []struct {
		name     string
		answers  map[string]string
		base     string
		current  string
		bases    []string
		problem  bool
		truncate bool
	}{
		{
			name: "origin_head_first",
			answers: map[string]string{
				studioRefsArgs: "origin/feature-a\norigin/HEAD\norigin/trunk\norigin\nfeature-a\ntrunk",
				"symbolic-ref --quiet --short refs/remotes/origin/HEAD": "origin/trunk",
				"symbolic-ref --quiet --short HEAD":                     "feature-a",
			},
			base:    "origin/trunk",
			current: "feature-a",
			bases:   []string{"origin/trunk", "origin/feature-a", "feature-a", "trunk"},
		},
		{
			name: "only_line_endings_are_delimiters",
			answers: map[string]string{
				studioRefsArgs: "origin/release\r\norigin/release\u00a0\r\n\u2003topic\n bad\n",
				"symbolic-ref --quiet --short refs/remotes/origin/HEAD": "origin/release\u00a0\r\n",
				"symbolic-ref --quiet --short HEAD":                     "\u2003topic\n",
			},
			base:    "origin/release\u00a0",
			current: "\u2003topic",
			bases:   []string{"origin/release\u00a0", "origin/release", "\u2003topic"},
		},
		{
			name: "missing_default_does_not_select_sibling",
			answers: map[string]string{
				studioRefsArgs: "origin/release\nmain\n",
				"symbolic-ref --quiet --short refs/remotes/origin/HEAD": "origin/release\u00a0\n",
			},
			problem: true,
			bases:   []string{},
		},
		{
			name: "default_cannot_round_trip_through_json",
			answers: map[string]string{
				studioRefsArgs: "origin/topic\xff\norigin/topic\ufffd\n",
				"symbolic-ref --quiet --short refs/remotes/origin/HEAD": "origin/topic\xff\n",
			},
			problem: true,
			bases:   []string{},
		},
		{
			name: "falls_back_to_main",
			answers: map[string]string{
				studioRefsArgs: "origin/topic\norigin/main\nmain",
			},
			base:  "origin/main",
			bases: []string{"origin/main", "origin/topic", "main"},
		},
		{
			name: "local_only_repository",
			answers: map[string]string{
				studioRefsArgs:                      "develop\nrelease",
				"symbolic-ref --quiet --short HEAD": "develop",
			},
			base:    "develop",
			current: "develop",
			bases:   []string{"develop", "release"},
		},
		{
			name: "unsafe_refs_dropped",
			answers: map[string]string{
				studioRefsArgs: "origin/main\n-x\nbad..ref\nok/branch",
			},
			base:  "origin/main",
			bases: []string{"origin/main", "ok/branch"},
		},
		{
			name:    "git_fails",
			answers: map[string]string{},
			base:    studioWorkNewFallbackBase,
			bases:   []string{},
			problem: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := studioWorkRepoChoice(context.Background(), fakeStudioGit(tc.answers), repo)
			if got.Path != repo || got.Name != filepath.Base(repo) {
				t.Fatalf("path/name = %q %q", got.Path, got.Name)
			}
			if got.DefaultBase != tc.base || got.Current != tc.current || !reflect.DeepEqual(got.Bases, tc.bases) {
				t.Fatalf("got base %q current %q bases %v", got.DefaultBase, got.Current, got.Bases)
			}
			if (got.Unreadable != "") != tc.problem {
				t.Fatalf("unreadable = %q", got.Unreadable)
			}
		})
	}

	t.Run("missing_folder", func(t *testing.T) {
		got := studioWorkRepoChoice(context.Background(), fakeStudioGit(nil), filepath.Join(repo, "gone"))
		if got.Unreadable == "" || got.DefaultBase != studioWorkNewFallbackBase {
			t.Fatalf("missing folder: %+v", got)
		}
	})

	t.Run("truncates_long_lists", func(t *testing.T) {
		var refs []string
		for i := 0; i < studioWorkNewOptionsMaxRefs+20; i++ {
			refs = append(refs, "origin/topic-"+strings.Repeat("a", 1+i%5)+"-"+string(rune('a'+i%26))+strings.Repeat("b", i/26))
		}
		refs = append(refs, "origin/main")
		got := studioWorkRepoChoice(context.Background(), fakeStudioGit(map[string]string{studioRefsArgs: strings.Join(refs, "\n")}), repo)
		if !got.BasesTruncated || len(got.Bases) != studioWorkNewOptionsMaxRefs || got.Bases[0] != "origin/main" {
			t.Fatalf("truncation: %d %v first %q", len(got.Bases), got.BasesTruncated, got.Bases[0])
		}
	})
}

func TestStudioWorkNewExactBase(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	x.project = x.repo
	const current = "\u2003topic"
	const base = "origin/release\u00a0"
	x.git(t, "init", "-q", "-b", current)
	x.git(t, "commit", "-q", "--allow-empty", "-m", "test: initialize the lane project")
	x.git(t, "update-ref", "refs/remotes/"+base, "HEAD")
	x.git(t, "update-ref", "refs/remotes/origin/release", "HEAD")
	x.git(t, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/"+base)

	w := x.get(studioWorkNewOptionsPath+"?parent="+x.parentKey, x.session)
	var options studioWorkNewOptions
	if err := json.Unmarshal(w.Body.Bytes(), &options); err != nil || len(options.Repositories) != 1 {
		t.Fatalf("options: %d %s", w.Code, w.Body.String())
	}
	choice := options.Repositories[0]
	wantBases := []string{base, "origin/release", current}
	if choice.Current != current || choice.DefaultBase != base || !reflect.DeepEqual(choice.Bases, wantBases) {
		t.Errorf("got current %q, default %q and bases %q", choice.Current, choice.DefaultBase, choice.Bases)
	}
	for _, requested := range []string{"", base, "origin/release"} {
		req := studioWorkNewPrepareRequest{Parent: x.parentKey, Repo: x.repo, Base: requested, Branch: "lane/example", Brief: "Review the example."}
		w := x.post(studioWorkNewPrepare, req, x.formToken(), x.session)
		var prep studioWorkNewReply
		if err := json.Unmarshal(w.Body.Bytes(), &prep); err != nil || prep.Preview == nil {
			t.Fatalf("prepare: %d %s", w.Code, w.Body.String())
		}
		want := requested
		if want == "" {
			want = base
		}
		if prep.Preview.Base != want {
			t.Errorf("requested %q, got %q, want %q", requested, prep.Preview.Base, want)
		}
	}
}

func TestStudioWorkNewOptionsEndpoint(t *testing.T) {
	env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)

	w := env.get("api/v2/work/new/options?parent="+env.parentKey, env.session)
	if w.Code != http.StatusOK {
		t.Fatalf("options: %d %s", w.Code, w.Body.String())
	}
	var got studioWorkNewOptions
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	studioValidateServed(t, "workNewOptions", w.Body.Bytes())
	if got.Parent != env.parentKey || len(got.Repositories) != 1 || got.Repositories[0].Path != env.repo || got.Repositories[0].Name != "example-repo" {
		t.Fatalf("repositories: %+v", got)
	}
	if got.Repositories[0].DefaultBase == "" || got.Repositories[0].Bases == nil {
		t.Fatalf("repository choice incomplete: %+v", got.Repositories[0])
	}
	if got.Lanes == nil || !got.Lanes.Enabled || got.Lanes.MaxActive != 2 || got.Lanes.MaxPerDay != 6 || got.Hold != "" {
		t.Fatalf("lanes: %+v hold %q", got.Lanes, got.Hold)
	}
	if strings.Contains(w.Body.String(), env.otherRepo) {
		t.Fatal("options listed a repository the coordinator does not track")
	}

	if w := env.get("api/v2/work/new/options?parent=lzzzzzzzzzzzz", env.session); w.Code != http.StatusNotFound {
		t.Fatalf("unknown parent: %d %s", w.Code, w.Body.String())
	}
	if w := env.get("api/v2/work/new/options?parent="+env.parentKey, ""); w.Code == http.StatusOK {
		t.Fatalf("no session must not be served: %d", w.Code)
	}
	remote := httptest.NewRecorder()
	env.handler.changes.serveStudioWorkNewOptions(remote, httptest.NewRequest(http.MethodGet, "/api/v2/work/new/options?parent="+env.parentKey, nil), env.session, true)
	if remote.Code != http.StatusForbidden {
		t.Fatalf("remote person session: %d %s", remote.Code, remote.Body.String())
	}
	env.handler.changes.personSession = func(string) bool { return false }
	if w := env.get("api/v2/work/new/options?parent="+env.parentKey, env.session); w.Code != http.StatusForbidden {
		t.Fatalf("non-person session: %d %s", w.Code, w.Body.String())
	}
}

func TestStudioWorkNewOptionsRefusedRemotely(t *testing.T) {
	h := newRemoteHarness(t)
	h.pairAndSignIn()
	w := h.do(http.MethodGet, "/api/v2/work/new/options?parent=l000000000001", nil, nil)
	if w.Code == http.StatusOK {
		t.Fatalf("remote options must not be served: %d %s", w.Code, w.Body.String())
	}
	rec := httptest.NewRecorder()
	(&studioAPI{}).serveWork(rec, httptest.NewRequest(http.MethodGet, "/x", nil), nil, "", studioWorkNewOptionsPath, true)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("serveWork without a handler: %d", rec.Code)
	}
}

func TestStudioWorkNewRefusalsNameTheField(t *testing.T) {
	env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
	cases := []struct {
		name  string
		req   studioWorkNewPrepareRequest
		field string
	}{
		{"parent", studioWorkNewPrepareRequest{Parent: "", Repo: env.repo, Branch: "cb/x", Brief: "Fictional brief."}, "parent"},
		{"repo", studioWorkNewPrepareRequest{Parent: env.parentKey, Repo: env.otherRepo, Branch: "cb/x", Brief: "Fictional brief."}, "repo"},
		{"base", studioWorkNewPrepareRequest{Parent: env.parentKey, Repo: env.repo, Base: "bad..ref", Branch: "cb/x", Brief: "Fictional brief."}, "base"},
		{"padded base", studioWorkNewPrepareRequest{Parent: env.parentKey, Repo: env.repo, Base: "origin/main ", Branch: "cb/x", Brief: "Fictional brief."}, "base"},
		{"branch", studioWorkNewPrepareRequest{Parent: env.parentKey, Repo: env.repo, Branch: "has space", Brief: "Fictional brief."}, "branch"},
		{"id", studioWorkNewPrepareRequest{Parent: env.parentKey, Repo: env.repo, ID: "Bad_ID", Branch: "cb/x", Brief: "Fictional brief."}, "id"},
		{"brief", studioWorkNewPrepareRequest{Parent: env.parentKey, Repo: env.repo, Branch: "cb/x", Brief: "  "}, "brief"},
		{"route", studioWorkNewPrepareRequest{Parent: env.parentKey, Repo: env.repo, Branch: "cb/x", Brief: "Fictional brief.", Route: "no-such-route"}, "route"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := env.post(studioWorkNewPrepare, tc.req, env.formToken(), env.session)
			var rep studioWorkNewReply
			if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil || rep.Result == nil || rep.Result.Outcome != "refused" {
				t.Fatalf("expected refusal, got %d %s", w.Code, w.Body.String())
			}
			studioValidateServed(t, "workNewReply", w.Body.Bytes())
			if rep.Result.Field != tc.field {
				t.Fatalf("field = %q, want %q (%s)", rep.Result.Field, tc.field, rep.Result.Text)
			}
		})
	}
}

func TestStudioWorkNewBriefOnlyUsesDefaults(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", env.repo, "-c", "user.name=Example", "-c", "user.email=person@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "trunk")
	git("commit", "-q", "--allow-empty", "-m", "init")

	w := env.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
		Parent: env.parentKey, Repo: env.repo, Branch: "lane/fix-docs-links", Brief: "Fictional brief.",
	}, env.formToken(), env.session)
	var prep studioWorkNewReply
	if err := json.Unmarshal(w.Body.Bytes(), &prep); err != nil || prep.Preview == nil {
		t.Fatalf("prepare: %d %s", w.Code, w.Body.String())
	}
	if prep.Preview.Base != "trunk" || prep.Preview.ID != "lane-fix-docs-links" {
		t.Fatalf("defaults: base %q id %q", prep.Preview.Base, prep.Preview.ID)
	}
}
