package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/winbatch"
)

const (
	studioWorkNewOptionsPath    = "api/v2/work/new/options"
	studioWorkNewOptionsMaxRefs = 200
	studioWorkNewGitTimeout     = 5 * time.Second
	studioWorkNewFallbackBase   = "origin/main"
)

type studioWorkRepoOption struct {
	Path           string   `json:"path"`
	Name           string   `json:"name"`
	DefaultBase    string   `json:"defaultBase"`
	Current        string   `json:"current,omitempty"`
	Bases          []string `json:"bases"`
	BasesTruncated bool     `json:"basesTruncated,omitempty"`
	Unreadable     string   `json:"unreadable,omitempty"`
}

type studioWorkLaneCaps struct {
	Enabled   bool `json:"enabled"`
	Running   int  `json:"running"`
	MaxActive int  `json:"maxActive"`
	Today     int  `json:"today"`
	MaxPerDay int  `json:"maxPerDay"`
}

type studioWorkNewOptions struct {
	SchemaVersion int                    `json:"schemaVersion"`
	Parent        string                 `json:"parent"`
	Repositories  []studioWorkRepoOption `json:"repositories"`
	Lanes         *studioWorkLaneCaps    `json:"lanes,omitempty"`
	Hold          string                 `json:"hold,omitempty"`
}

type studioGitRunner func(ctx context.Context, repo string, args ...string) (string, error)

func studioRunGit(ctx context.Context, repo string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, studioWorkNewGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
	cmd.Env = append(envvar.WithoutSupervisorSession(os.Environ()), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	cmd.WaitDelay = time.Second
	var out bytes.Buffer
	cmd.Stdout = &out
	winbatch.Quote(cmd)
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return out.String(), nil
}

func studioWorkRefName(line string) string {
	if ref, ok := strings.CutSuffix(line, "\n"); ok {
		return strings.TrimSuffix(ref, "\r")
	}
	return line
}

func studioWorkRepoChoice(ctx context.Context, run studioGitRunner, repo string) studioWorkRepoOption {
	opt := studioWorkRepoOption{Path: repo, Name: filepath.Base(repo), Bases: []string{}}
	if st, err := os.Stat(repo); err != nil || !st.IsDir() {
		opt.Unreadable = "This folder is not on this device any more."
		opt.DefaultBase = studioWorkNewFallbackBase
		return opt
	}
	refs, err := run(ctx, repo, "for-each-ref", "--format=%(refname:short)", "--sort=-committerdate", "refs/remotes/origin", "refs/heads")
	if err != nil {
		opt.Unreadable = "Its branches could not be read with git."
		opt.DefaultBase = studioWorkNewFallbackBase
		return opt
	}
	seen := map[string]bool{}
	var remote, local []string
	for line := range strings.Lines(refs) {
		ref := studioWorkRefName(line)
		if ref == "" || ref == "origin" || strings.HasSuffix(ref, "/HEAD") || seen[ref] || !studioWorkValidRef(ref) {
			continue
		}
		seen[ref] = true
		if strings.HasPrefix(ref, "origin/") {
			remote = append(remote, ref)
		} else {
			local = append(local, ref)
		}
	}
	if out, err := run(ctx, repo, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		head := studioWorkRefName(out)
		if !seen[head] {
			opt.Unreadable = "The branch named by origin/HEAD could not be matched to a local ref."
			return opt
		}
		opt.DefaultBase = head
	}
	if out, err := run(ctx, repo, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		if cur := studioWorkRefName(out); studioWorkValidRef(cur) {
			opt.Current = cur
		}
	}
	if opt.DefaultBase == "" {
		for _, c := range []string{"origin/main", "origin/master", "main", "master"} {
			if seen[c] {
				opt.DefaultBase = c
				break
			}
		}
	}
	all := append(remote, local...)
	if opt.DefaultBase == "" {
		if len(all) > 0 {
			opt.DefaultBase = all[0]
		} else {
			opt.DefaultBase = studioWorkNewFallbackBase
		}
	}
	ordered := []string{}
	if seen[opt.DefaultBase] {
		ordered = append(ordered, opt.DefaultBase)
	}
	for _, ref := range all {
		if ref != opt.DefaultBase {
			ordered = append(ordered, ref)
		}
	}
	if len(ordered) > studioWorkNewOptionsMaxRefs {
		ordered = ordered[:studioWorkNewOptionsMaxRefs]
		opt.BasesTruncated = true
	}
	opt.Bases = ordered
	return opt
}

func (c *panelChanges) studioWorkNewOptions(ctx context.Context, key string, run studioGitRunner) (studioWorkNewOptions, string) {
	out := studioWorkNewOptions{SchemaVersion: studioSchemaVersion, Parent: key, Repositories: []studioWorkRepoOption{}}
	if !panelKeyPattern.MatchString(key) {
		return out, "Choose a coordinator."
	}
	entry, _, _, ok := panelEntry(c.registry, key)
	if !ok {
		return out, "This coordinator is not registered on this device."
	}
	cfg, ok := clientConfig(entry)
	if !ok {
		return out, "This coordinator's configuration could not be read."
	}
	_, out.Hold = studioWorkParentHoldReason(cfg, c.now().UTC())
	repos := append([]string(nil), studioWorkParentRepos(cfg)...)
	for _, repo := range repos {
		out.Repositories = append(out.Repositories, studioWorkRepoChoice(ctx, run, repo))
	}
	if lf, _, err := nativelane.Load(cfg.Loop.StateDir); err == nil {
		now := c.now().UTC()
		out.Lanes = &studioWorkLaneCaps{
			Enabled:   lf.Enabled,
			Running:   nativelane.ActiveOrUnknown(lf),
			MaxActive: lf.MaxActive,
			Today:     nativelane.SpawnedSince(lf, now.Add(-24*time.Hour)),
			MaxPerDay: lf.MaxPerDay,
		}
	}
	return out, ""
}

func (c *panelChanges) serveStudioWorkNewOptions(w http.ResponseWriter, r *http.Request, session string, remote bool) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if remote || c == nil || !c.isStrictPersonSession(session) {
		http.Error(w, studioWorkNewRefusal, http.StatusForbidden)
		return
	}
	body, problem := c.studioWorkNewOptions(r.Context(), r.URL.Query().Get("parent"), studioRunGit)
	if problem != "" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(problem + "\n"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}
