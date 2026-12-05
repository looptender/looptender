package sharedpaths

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

type repositoryInput struct{ root, base string }
type memberInput struct{ path string }
type memberPaths struct {
	repo  int
	work  string
	paths map[string]struct{}
}
type acquiredMember struct {
	r       repository
	repo    int
	index   string
	entries []indexEntry
}

// collectRepositories is the single native acquisition sequence. Only the
// command's admitted descriptor may supply its roots/members. A return error
// always discards all partial sets. Wire admission is deliberately separate.
func collectRepositories(ctx context.Context, b budget, repos []repositoryInput, members []memberInput) ([]memberPaths, error) {
	return collectWithProgram(ctx, b, repos, members, acquireGuardianExecutable)
}

// The production caller fixes acquisition to the held current executable. This
// private seam permits closure-failure qualification without starting a process.
func collectWithProgram(ctx context.Context, b budget, repos []repositoryInput, members []memberInput, acquire func() (*guardianExecutable, error)) (out []memberPaths, err error) {
	if b.check() != nil || ctx.Err() != nil || len(repos) == 0 || len(repos) > 16 || len(members) == 0 || len(members) > 32 {
		return nil, errUnavailable
	}
	program, e := acquire()
	if e != nil {
		return nil, e
	}
	defer func() {
		if program.check() != nil && err != errCleanupUnknown {
			err = errUnavailable
		}
		if program.close() != nil {
			err = errCleanupUnknown
		}
		if (b.check() != nil || ctx.Err() != nil) && err != errCleanupUnknown {
			err = errUnavailable
		}
		if err != nil {
			out = nil
		}
	}()
	a := newAcquisition(b)
	defer func() {
		if a.cleanupFailed {
			err = errCleanupUnknown
			out = nil
		}
	}()
	configured := make([]repository, len(repos))
	roots := []string{}
	for i, input := range repos {
		if !oid(input.base) {
			return nil, errUnavailable
		}
		r, e := a.associate(input.root)
		if e != nil {
			return nil, e
		}
		for j := 0; j < i; j++ {
			if sameIdentity(configured[j].commonID, r.commonID) {
				return nil, errUnavailable
			}
		}
		configured[i] = r
		roots = append(roots, r.work, r.admin, r.common)
	}
	acquired := make([]acquiredMember, len(members))
	for i, input := range members {
		r, e := a.associate(input.path)
		if e != nil {
			return nil, e
		}
		match := -1
		for j, c := range configured {
			if sameIdentity(c.commonID, r.commonID) {
				if match != -1 {
					return nil, errUnavailable
				}
				match = j
			}
		}
		if match == -1 {
			return nil, errUnavailable
		}
		acquired[i] = acquiredMember{r: r, repo: match}
		roots = append(roots, r.work, r.admin, r.common)
	}
	s, e := newScratch(a, roots)
	if e != nil {
		return nil, e
	}
	g := gitSession{program: program, s: s, b: b, ctx: ctx, settled: true}
	defer func() {
		if g.settled {
			if s.cleanup() != nil || s.cleanupFailed {
				err = errCleanupUnknown
			}
		} else {
			_ = s.close()
			err = errCleanupUnknown
		}
		if err == nil && (a.closeBracket() != nil || b.check() != nil || ctx.Err() != nil) {
			err = errUnavailable
		}
		if err != nil {
			out = nil
		}
	}()
	if s.create("empty", nil, nil) != nil || s.mkdir("hooks") != nil || s.mkdir("parser") != nil {
		return nil, errUnavailable
	}
	version, e := g.run(nil, "", "--version")
	if e != nil || version.code != 0 || string(version.out) != "git version 2.50.1 (Apple Git-155)\n" {
		return nil, errUnavailable
	}
	configs := map[string]bool{}
	for i := range acquired {
		m := &acquired[i]
		r := m.r
		if !configs[r.common] {
			raw, e := a.read(filepath.Join(r.common, "config"), maxConfig)
			if e != nil {
				return nil, e
			}
			name := fmt.Sprintf("config-%d", i)
			if s.create(name, raw, nil) != nil {
				return nil, errUnavailable
			}
			result, pe := g.run(nil, "", "config", "--file", filepath.Join(s.path, name), "--no-includes", "--null", "--list")
			// Source binding closes on parser failure as well as success.
			if s.verify(name, raw) != nil || pe != nil || result.code != 0 || configPolicy(result.out) != nil {
				return nil, errUnavailable
			}
			if a.scanPackNames(r.common) != nil {
				return nil, errUnavailable
			}
			configs[r.common] = true
		}
		raw, e := a.read(filepath.Join(r.admin, "index"), maxIndex)
		if e != nil {
			return nil, e
		}
		entries, e := parseIndex(raw)
		if e != nil {
			return nil, e
		}
		m.entries = entries
		name := fmt.Sprintf("index-%d", i)
		source := a.observations[filepath.Join(r.admin, "index")].meta
		if s.create(name, raw, &source) != nil {
			return nil, errUnavailable
		}
		// Keep the copied index immutable. Git's post-result refresh cannot
		// publish a replacement while this exclusively owned sentinel exists.
		if s.create(name+".lock", nil, nil) != nil {
			return nil, errUnavailable
		}
		m.index = filepath.Join(s.path, name)
	}
	// All configuration, index and association gates precede repository Git.
	unique := map[string]memberPaths{}
	total := 0
	for _, m := range acquired {
		if prior, ok := unique[m.r.work]; ok {
			out = append(out, prior)
			continue
		}
		base := repos[m.repo].base
		commit, e := g.run(&m.r, m.index, "cat-file", "-t", base)
		if e != nil || commit.code != 0 || string(commit.out) != "commit\n" {
			return nil, errUnavailable
		}
		ancestor, e := g.run(&m.r, m.index, "merge-base", "--is-ancestor", base, m.r.head)
		if e != nil || ancestor.code != 0 {
			return nil, errUnavailable
		}
		tree, e := g.run(&m.r, m.index, "ls-tree", "-r", "-z", "--full-tree", base)
		if e != nil || tree.code != 0 {
			return nil, errUnavailable
		}
		baseEntries, e := treePaths(tree.out)
		if e != nil {
			return nil, e
		}
		links := map[string]bool{}
		for _, entry := range baseEntries {
			if entry.gitlink {
				links[entry.path] = true
			}
		}
		for _, entry := range m.entries {
			if entry.mode == 0160000 {
				links[entry.path] = true
			}
		}
		roots := make([]string, 0, len(links))
		for p := range links {
			roots = append(roots, p)
		}
		sort.Strings(roots)
		// Endpoint union: outer root excludes any nested replacement/interior.
		compact := roots[:0]
		for _, p := range roots {
			if len(compact) == 0 || !below(p, compact[len(compact)-1]) {
				compact = append(compact, p)
			}
		}
		roots = compact
		if _, e = a.scanAttributes(m.r, roots); e != nil {
			return nil, e
		}
		diffArgs := []string{"diff", "--raw", "-z", "--no-abbrev", "--no-ext-diff", "--no-textconv", "--no-renames", "--ignore-submodules=all", base, "--"}
		first, e := g.run(&m.r, m.index, diffArgs...)
		if e != nil || first.code != 0 {
			return nil, errUnavailable
		}
		paths, e := rawPaths(first.out, roots)
		if e != nil {
			return nil, e
		}
		if _, e = a.scanAttributes(m.r, roots); e != nil {
			return nil, e
		}
		second, e := g.run(&m.r, m.index, diffArgs...)
		if e != nil || second.code != 0 || !bytes.Equal(first.out, second.out) {
			return nil, errUnavailable
		}
		total += len(paths)
		if total > 16384 {
			return nil, errUnavailable
		}
		item := memberPaths{repo: m.repo, work: m.r.work, paths: paths}
		unique[m.r.work] = item
		out = append(out, item)
	}
	if a.closeBracket() != nil {
		return nil, errUnavailable
	}
	return out, nil
}

// A configured repository can be a main or standard linked worktree. The first
// implementation requires the supplied member path to name that exact root;
// it does not silently climb into another project from an unbound subdirectory.
func cleanAbsolute(p string) bool {
	return filepath.IsAbs(p) && filepath.Clean(p) == p && len(p) <= maxPathBytes && !strings.ContainsRune(p, 0)
}
