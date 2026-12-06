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
	"github.com/looptender/looptender/internal/userdir"
)

// The Cortex root is the directory that holds projects/registry.json and one
// <slug>/memory folder per project. Every cortex command, init's Cortex
// lookup and memory migrate's default destination use the root this file
// chooses, in this order (docs/project-work.md#where-cortex-lives):
//
//  1. LOOPTENDER_CORTEX_ROOT (or KEEPGOING_CORTEX_ROOT), when set. It must be
//     an absolute, clean path; anything else is refused, never skipped.
//  2. The canonical root, when it holds registry.json: looptender/projects
//     under $XDG_CONFIG_HOME, or under ~/.config when that is unset (on
//     Windows, the platform root below).
//  3. The platform root, when it holds registry.json: projects under the
//     tool's directory in the user configuration directory (on macOS
//     ~/Library/Application Support/<looptender|keepgoing>/projects). This is
//     where builds before this one registered projects, so a registry there
//     keeps working and nothing is moved.
//  4. Otherwise the canonical root, which cortex init creates.
//
// Choosing reads directory entries only (lstat); it opens no memory file and
// does not read the registry's contents.

const (
	cortexRootFromEnv       = "environment"
	cortexRootFromCanonical = "canonical"
	cortexRootFromPlatform  = "platform"
	cortexRootFromDefault   = "default"
)

type cortexRootChoice struct {
	Path      string // the root in effect, not yet validated
	Source    string // one of cortexRootFrom*
	EnvName   string // the variable's name when Source is environment
	Canonical string // the canonical root ("" when it cannot be determined)
	Platform  string // the platform root ("" when it cannot be determined)
}

// cortexCanonicalRoot is looptender/projects under $XDG_CONFIG_HOME, or under
// ~/.config when that is unset or not absolute. On Windows it is the
// platform root: there is no ~/.config convention to follow.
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

// cortexPlatformRoot is projects under the tool's directory in the user
// configuration directory, where builds before the canonical root kept it.
func cortexPlatformRoot() (string, error) {
	return userdir.Config("projects")
}

// chooseCortexRoot applies the documented order. It fails only when the
// variable is set to something unusable, or when no root can be determined.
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

// cortexRootInsideToolFolders reports whether a root named by the variable
// lies in, or is, one of the folders memory may never go in: the tool's
// configuration and state directories, the loop registry, and registered
// loops' state and configuration folders. The platform root itself is
// allowed, since builds before the canonical root kept Cortex there. It is
// decided before any command creates a lock or folder under the root.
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

// cortexRootHasRegistry reports whether root/registry.json is there in any
// form. A symlink or other odd entry still counts: the registry loader then
// refuses it with its own message, rather than another root being chosen
// silently.
func cortexRootHasRegistry(root string) bool {
	_, err := os.Lstat(filepath.Join(root, cortexRegistryFileName))
	return err == nil
}

// cortexRootProjectFolders lists the slug-named folders under root that hold
// a memory entry: the stores a registry could name. Names only; nothing is
// opened.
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

// cortexRootReport is what doctor says about the Cortex root: the one in
// effect, why, and any other root that holds stores or a registry the
// commands do not read.
type cortexRootReport struct {
	Choice   cortexRootChoice
	Err      error
	Unread   []string // other roots holding registry.json that are not read
	Orphaned []string // project folders under the canonical root with no registry there, while another root is in effect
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

// doctorCortexRoot reports the Cortex root in effect and why, and warns when
// another root holds a registry that is not read, or when the canonical root
// holds project folders that no registry in effect can name. It reads
// directory entries only and changes nothing.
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
			"Nothing is moved or removed. To use it, set "+envvar.CortexRoot.Name()+"="+other+", or register those projects again with looptender cortex init. "+guide)
	}
	if len(c.Orphaned) > 0 {
		r.add("cortex.root.canonical", "warning",
			fmt.Sprintf("%s, the canonical Cortex location, holds %d project folder(s) (%s) but no registry, while %s is in effect, so cortex commands and init's Cortex lookup do not see them.", ch.Canonical, len(c.Orphaned), strings.Join(c.Orphaned, ", "), ch.Path),
			"Nothing is moved. To make it the root, run "+envvar.CortexRoot.Name()+"="+ch.Canonical+" looptender cortex init --project DIR --slug NAME once for each project, using the folder's name as the slug; once it holds a registry it is used without the variable. "+guide)
	}
}
