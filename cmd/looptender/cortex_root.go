package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/shellline"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	cortexRootFromEnv       = "environment"
	cortexRootFromCanonical = "canonical"
	cortexRootFromPlatform  = "platform"
	cortexRootFromDefault   = "default"
)

type cortexRootChoice struct {
	Path      string
	Source    string
	EnvName   string
	Canonical string
	Platform  string
}

func cortexCanonicalRoot() (string, error) {
	if runtime.GOOS == "windows" {
		return cortexPlatformRoot()
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" && filepath.IsAbs(x) {
		return filepath.Join(filepath.Clean(x), userdir.Name, "projects"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return "", errors.New("home directory is unavailable")
	}
	return filepath.Join(home, ".config", userdir.Name, "projects"), nil
}

func cortexPlatformRoot() (string, error) {
	return userdir.Config("projects")
}

func chooseCortexRoot() (cortexRootChoice, error) {
	var c cortexRootChoice
	c.Canonical, _ = cortexCanonicalRoot()
	c.Platform, _ = cortexPlatformRoot()
	raw, name, err := envvar.CortexRoot.Path()
	if err != nil {
		return c, safeErr("%s", err.Error())
	}
	if raw != "" {
		if !filepath.IsAbs(raw) || filepath.Clean(raw) != raw {
			return c, safeErr("%s must be an absolute, clean path", name)
		}
		if cortexRootInsideToolFolders(raw, c.Platform) {
			return c, safeErr("%s names a folder inside looptender's own configuration or state directories, the loop registry or a registered loop's folders; name a folder outside them (the platform projects folder itself is allowed)", name)
		}
		c.Path, c.Source, c.EnvName = raw, cortexRootFromEnv, name
		return c, nil
	}
	switch {
	case c.Canonical != "" && cortexRootHasRegistry(c.Canonical):
		c.Path, c.Source = c.Canonical, cortexRootFromCanonical
	case c.Platform != "" && cortexRootHasRegistry(c.Platform):
		c.Path, c.Source = c.Platform, cortexRootFromPlatform
	case c.Canonical != "":
		c.Path, c.Source = c.Canonical, cortexRootFromDefault
	case c.Platform != "":
		c.Path, c.Source = c.Platform, cortexRootFromDefault
	default:
		return c, safeErr("user configuration directory is unavailable")
	}
	return c, nil
}

func cortexRootInsideToolFolders(raw, platform string) bool {
	check := raw
	if r, err := canonicalFuturePath(raw); err == nil {
		check = r
	}
	if platform != "" {
		p := platform
		if r, err := canonicalFuturePath(platform); err == nil {
			p = r
		}
		if filepath.Clean(check) == filepath.Clean(p) {
			return false
		}
	}
	return control.DecisionsRecordUnder(check, memoryDirForbiddenRootsFor("", ""))
}

func cortexRootHasRegistry(root string) bool {
	_, err := os.Lstat(filepath.Join(root, cortexRegistryFileName))
	return err == nil
}

func cortexRootProjectFolders(root string) []string {
	if root == "" {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, de := range entries {
		if !control.ValidCortexSlug(de.Name()) {
			continue
		}
		info, err := os.Lstat(filepath.Join(root, de.Name()))
		if err != nil || !info.IsDir() {
			continue
		}
		if _, err := os.Lstat(filepath.Join(root, de.Name(), "memory")); err == nil {
			out = append(out, de.Name())
		}
	}
	sort.Strings(out)
	return out
}

type cortexRootReport struct {
	Choice   cortexRootChoice
	Err      error
	Unread   []string
	Orphaned []string
}

func lookCortexRoot() cortexRootReport {
	c, err := chooseCortexRoot()
	r := cortexRootReport{Choice: c, Err: err}
	if err != nil {
		return r
	}
	seen := map[string]bool{filepath.Clean(c.Path): true}
	for _, other := range []string{c.Canonical, c.Platform} {
		if other == "" || seen[filepath.Clean(other)] {
			continue
		}
		seen[filepath.Clean(other)] = true
		if cortexRootHasRegistry(other) {
			r.Unread = append(r.Unread, other)
		}
	}
	if c.Canonical != "" && filepath.Clean(c.Canonical) != filepath.Clean(c.Path) && !cortexRootHasRegistry(c.Canonical) {
		r.Orphaned = cortexRootProjectFolders(c.Canonical)
	}
	return r
}

func doctorCortexRoot(r *doctorReport, c cortexRootReport) {
	const guide = "See \"Where Cortex lives\" in docs/project-work.md."
	if c.Err != nil {
		r.add("cortex.root", "error", "The Cortex root cannot be chosen: "+c.Err.Error()+". Cortex commands, init's Cortex lookup and memory migrate's default destination refuse until it can.", "Set "+envvar.CortexRoot.Name()+" to an absolute, clean path, or unset it. "+guide)
		return
	}
	ch := c.Choice
	var msg string
	switch ch.Source {
	case cortexRootFromEnv:
		msg = "Cortex root: " + ch.Path + ", set by " + ch.EnvName + "."
	case cortexRootFromCanonical:
		msg = "Cortex root: " + ch.Path + ", the canonical location, which holds the project registry."
	case cortexRootFromPlatform:
		msg = "Cortex root: " + ch.Path + ", where earlier builds registered projects; it holds the project registry, so it is kept."
		if ch.Canonical != "" {
			msg += " The canonical location is " + ch.Canonical + "."
		}
	default:
		msg = "Cortex root: " + ch.Path + ", the canonical location; no project is registered yet."
	}
	r.add("cortex.root", "ok", msg, "")
	for i, other := range c.Unread {
		r.add(fmt.Sprintf("cortex.root.unread.%d", i+1), "warning",
			"A project registry at "+other+" is not read while "+ch.Path+" is in effect, so projects registered only there are not seen by cortex commands or init's Cortex lookup.",
			"Nothing is moved or removed. To use it, set "+shellline.Setting(runtime.GOOS, envvar.CortexRoot.Name(), other, unquoted)+", or register those projects again with looptender cortex init. "+guide)
	}
	if len(c.Orphaned) > 0 {
		r.add("cortex.root.canonical", "warning",
			fmt.Sprintf("%s, the canonical Cortex location, holds %d project folder(s) (%s) but no registry, while %s is in effect, so cortex commands and init's Cortex lookup do not see them.", ch.Canonical, len(c.Orphaned), strings.Join(c.Orphaned, ", "), ch.Path),
			"Nothing is moved. To make it the root, run "+shellline.Line{Set: []shellline.Var{{Name: envvar.CortexRoot.Name(), Value: ch.Canonical}}, Command: "looptender cortex init --project DIR --slug NAME"}.Text(runtime.GOOS, unquoted)+" once for each project, using the folder's name as the slug; once it holds a registry it is used without the variable. "+guide)
	}
}
