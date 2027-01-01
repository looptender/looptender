package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

const (
	backlogLimitPrompt = "Limit on open pull requests (a number; blank for no limit) []: "
	backlogRepoPrompt  = "GitHub repository to count, as OWNER/NAME ["
)

func (f setupFixture) remote(t *testing.T, name, url string) {
	t.Helper()
	cmd := exec.Command("git", "config", "--local", "remote."+name+".url", url)
	cmd.Dir = f.project
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git: %s %v", out, err)
	}
}

func (f setupFixture) backlog(t *testing.T) *config.PRBacklog {
	t.Helper()
	path := filepath.Join(f.destination, config.FileName)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), "pr_backlog") != (cfg.Loop.PRBacklog != nil) {
		t.Fatalf("key and setting disagree: %v\n%s", err, raw)
	}
	return cfg.Loop.PRBacklog
}

func TestInitShortWizardOffersTheOpenPullRequestLimit(t *testing.T) {
	onTerminal(t, true)
	task := "Fictional task, done when checked."
	for _, c := range []struct {
		name    string
		remotes map[string]string
		answers []string
		repo    string
		limit   int
		offer   string
		refused string
	}{
		{"answered", map[string]string{"origin": "https://github.com/example/project.git"}, []string{"7", ""}, "example/project", 7, "example/project", ""},
		{"another repository typed", map[string]string{"origin": "git@github.com:example/project.git"}, []string{"7", "example/other"}, "example/other", 7, "example/project", ""},
		{"skipped", map[string]string{"origin": "ssh://git@github.com/example/project"}, []string{""}, "", 0, "", ""},
		{"fork and upstream", map[string]string{"origin": "https://github.com/fork/project", "upstream": "https://github.com/example/project"}, []string{"7", "", "example/project"}, "example/project", 7, "", "repo must be OWNER/NAME on github.com"},
		{"a second remote elsewhere", map[string]string{"origin": "https://git.example.com/example/project", "mirror": "https://github.com/example/project"}, []string{"7", "example/project"}, "example/project", 7, "", ""},
		{"bad number", map[string]string{"origin": "https://github.com/example/project"}, []string{"some", "7", ""}, "example/project", 7, "example/project", "enter a whole number"},
		{"number out of range", map[string]string{"origin": "https://github.com/example/project"}, []string{"0", "7", ""}, "example/project", 7, "example/project", "max_open must be 1..5000"},
		{"bad repository", map[string]string{"origin": "https://github.com/example/project"}, []string{"7", "project", ""}, "example/project", 7, "example/project", "repo must be OWNER/NAME on github.com"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newSetupFixture(t)
			for name, url := range c.remotes {
				f.remote(t, name, url)
			}
			answers := append([]string{"example-loop", task, "claude"}, c.answers...)
			code, out, errOut := f.typed(t, f.shortArgs(), append(answers, "no", "example-loop")...)
			if code != 0 || !strings.Contains(out, backlogLimitPrompt) || !strings.Contains(out, "Every open one counts, drafts too. GitHub is read only at an ordinary wake") {
				t.Fatalf("%d %s %s", code, out, errOut)
			}
			if c.refused != "" && !strings.Contains(out, "  ! "+c.refused) {
				t.Fatalf("missing refusal %q:\n%s", c.refused, out)
			}
			got := f.backlog(t)
			if c.limit == 0 {
				if got != nil || strings.Contains(out, backlogRepoPrompt) || strings.Contains(out, "Open pull request limit: ") {
					t.Fatalf("skipped but set: %+v\n%s", got, out)
				}
				return
			}
			if got == nil || got.Repo != c.repo || got.MaxOpen != c.limit || !strings.Contains(out, backlogRepoPrompt+c.offer+"]: ") {
				t.Fatalf("got %+v\n%s", got, out)
			}
			review := strings.Index(out, "Open pull request limit: 7 in "+c.repo+"; ")
			if review < 0 || review > strings.Index(out, "To create this setup") {
				t.Fatalf("not reviewed before writing:\n%s", out)
			}
		})
	}
}

func TestInitDoesNotOfferTheOpenPullRequestLimitWithoutAGitHubRemote(t *testing.T) {
	onTerminal(t, true)
	for name, url := range map[string]string{
		"no remote":          "",
		"another host":       "https://git.example.com/example/project.git",
		"a lookalike host":   "https://github.com.example.com/example/project",
		"a local path":       "/srv/github.com/example/project",
		"not a repository":   "https://github.com/example",
		"more than a repo":   "https://github.com/example/project/tree",
		"an unknown SSH key": "git@github-example:example/project.git",
	} {
		t.Run(name, func(t *testing.T) {
			f := newSetupFixture(t)
			if url != "" {
				f.remote(t, "origin", url)
			}
			code, out, errOut := f.typed(t, f.shortArgs(), "example-loop", "Fictional task, done when checked.", "claude", "no", "example-loop")
			if code != 0 || strings.Contains(out, backlogLimitPrompt) || f.backlog(t) != nil {
				t.Fatalf("%d %s %s", code, out, errOut)
			}
		})
	}
}

func TestInitAdvancedOffersTheOpenPullRequestLimitOnlyOnATerminal(t *testing.T) {
	for _, terminal := range []bool{true, false} {
		onTerminal(t, terminal)
		f := newSetupFixture(t)
		f.remote(t, "origin", "https://example:fictional-secret@github.com/example/project.git")
		answers := []string{"example-loop", f.project, "", "Fictional task, done when checked.", "no", "codex", "", "", "", "", "", "", "", "", "", "", ""}
		if terminal {
			answers = append(answers, "9", "")
		}
		args := []string{"--directory", f.destination, "--agent-permissions", "none"}
		if terminal {
			args = append(args, "--advanced")
		}
		code, out, errOut := f.typed(t, args, answers...)
		if code != 0 || strings.Contains(out, backlogLimitPrompt) != terminal || strings.Contains(out+errOut, "fictional-secret") {
			t.Fatalf("terminal %t: %d %s %s", terminal, code, out, errOut)
		}
		if got := f.backlog(t); (got != nil) != terminal || (got != nil && (got.Repo != "example/project" || got.MaxOpen != 9)) {
			t.Fatalf("terminal %t: %+v", terminal, got)
		}
	}
}

func TestInitOpenPullRequestLimitFlags(t *testing.T) {
	for _, c := range []struct {
		name  string
		args  []string
		error string
	}{
		{"both", []string{"--pr-backlog-repo", "example/project", "--pr-backlog-max-open", "7"}, ""},
		{"neither", nil, ""},
		{"repository alone", []string{"--pr-backlog-repo", "example/project"}, "needed together"},
		{"number alone", []string{"--pr-backlog-max-open", "7"}, "needed together"},
		{"bad repository", []string{"--pr-backlog-repo", "https://github.com/example/project", "--pr-backlog-max-open", "7"}, "repo must be OWNER/NAME on github.com"},
		{"empty repository", []string{"--pr-backlog-repo", "", "--pr-backlog-max-open", "7"}, "repo must be OWNER/NAME on github.com"},
		{"zero", []string{"--pr-backlog-repo", "example/project", "--pr-backlog-max-open", "0"}, "max_open must be 1..5000"},
		{"too many", []string{"--pr-backlog-repo", "example/project", "--pr-backlog-max-open", "5001"}, "max_open must be 1..5000"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newSetupFixture(t)
			f.remote(t, "origin", "https://github.com/example/unused")
			code, out, errOut := f.run(t, append(f.args(), c.args...), "")
			if c.error != "" {
				if code != exitUsage || !strings.Contains(errOut, c.error) || !strings.Contains(errOut, "nothing was written") {
					t.Fatalf("%d %s", code, errOut)
				}
				wroteNothing(t, f)
				return
			}
			if code != 0 {
				t.Fatal(errOut)
			}
			got := f.backlog(t)
			if set := len(c.args) > 0; (got != nil) != set || strings.Contains(out, "Open pull request limit: 7 in example/project; ") != set {
				t.Fatalf("%+v\n%s", got, out)
			}
			if got != nil && (got.Repo != "example/project" || got.MaxOpen != 7) {
				t.Fatalf("%+v", got)
			}
		})
	}
	f := newSetupFixture(t)
	if code, _, errOut := f.run(t, []string{"--non-interactive", "--agent", "sessionpipe", "--name", "example-loop", "--session", "claude:example", "--pr-backlog-repo", "example/project", "--pr-backlog-max-open", "7"}, ""); code != exitUsage || !strings.Contains(errOut, "--pr-backlog-repo does not apply to --agent sessionpipe") {
		t.Fatalf("observed session: %d %s", code, errOut)
	}
}

func TestInitSucceedsCarriesTheOpenPullRequestLimit(t *testing.T) {
	block := "    pr_backlog: {repo: example/project, max_open: 7, refresh_interval: 20m, max_age: 2h, held_label: workflow-held}\n"
	set := config.PRBacklog{Repo: "example/project", MaxOpen: 7, RefreshInterval: config.Duration{Duration: 20 * time.Minute}, MaxAge: config.Duration{Duration: 2 * time.Hour}, HeldLabel: "workflow-held"}
	changed, other := set, config.PRBacklog{Repo: "example/other", MaxOpen: 3, RefreshInterval: config.Duration{Duration: 15 * time.Minute}, MaxAge: config.Duration{Duration: time.Hour}}
	changed.MaxOpen = 3
	for _, c := range []struct {
		name, block string
		args        []string
		want        *config.PRBacklog
		carried     bool
		warned      bool
	}{
		{"carried", block, nil, &set, true, false},
		{"none to carry", "", nil, nil, false, false},
		{"new number", block, []string{"--pr-backlog-repo", "example/project", "--pr-backlog-max-open", "3"}, &changed, false, false},
		{"new repository", block, []string{"--pr-backlog-repo", "example/other", "--pr-backlog-max-open", "3"}, &other, false, false},
		{"unreadable", "    pr_backlog: {repo: example}\n", nil, nil, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newSetupFixture(t)
			if code, _, errOut := f.run(t, f.args(), ""); code != 0 {
				t.Fatal(errOut)
			}
			pred := filepath.Join(f.destination, config.FileName)
			raw, err := os.ReadFile(pred)
			if err != nil {
				t.Fatal(err)
			}
			before := strings.Replace(string(raw), "loop:\n", "loop:\n"+c.block, 1)
			if err := os.WriteFile(pred, []byte(before), 0o600); err != nil {
				t.Fatal(err)
			}
			next := f
			next.destination = filepath.Join(f.root, "private", "example-next")
			args := []string{"--non-interactive", "--name", "example-next", "--agent", "codex", "--project", f.project, "--directory", next.destination, "--task", "Continue the fictional example task.", "--succeeds", pred}
			code, out, errOut := f.run(t, append(args, c.args...), "")
			if code != 0 {
				t.Fatal(errOut)
			}
			if got := next.backlog(t); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
			if strings.Contains(out, "(carried from the loop this one continues)") != c.carried || strings.Contains(errOut, "any limit it has on open pull requests is not carried") != c.warned {
				t.Fatalf("review:\n%s\n%s", out, errOut)
			}
			if after, err := os.ReadFile(pred); err != nil || string(after) != before {
				t.Fatalf("the continued loop's configuration changed: %v", err)
			}
		})
	}
}

func TestInitSucceedsAsksForTheOpenPullRequestLimitOnlyWhenNoneIsCarried(t *testing.T) {
	onTerminal(t, true)
	for _, carried := range []bool{true, false} {
		f := newSetupFixture(t)
		f.remote(t, "origin", "https://github.com/example/project")
		first := f.args()
		if carried {
			first = append(first, "--pr-backlog-repo", "example/project", "--pr-backlog-max-open", "7")
		}
		if code, _, errOut := f.run(t, first, ""); code != 0 {
			t.Fatal(errOut)
		}
		args := []string{"--name", "example-next", "--agent", "codex", "--project", f.project, "--task", "Continue the fictional example task.", "--with-goal=false", "--directory", filepath.Join(f.root, "private", "example-next"), "--dry-run", "--agent-permissions", "none", "--succeeds", filepath.Join(f.destination, config.FileName)}
		code, out, errOut := f.typed(t, args, make([]string, 30)...)
		if code != 0 || strings.Contains(out, backlogLimitPrompt) == carried || strings.Contains(out, "Open pull request limit: 7 in example/project (carried") != carried {
			t.Fatalf("carried %t: %d %s %s", carried, code, out, errOut)
		}
	}
}
