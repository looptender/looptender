package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type cortexCoordinatorFile struct {
	Name    string `json:"name"`
	Outcome string `json:"outcome"`
}

const (
	cortexFileCreated = "created"
	cortexFileKept    = "kept"
)

func cortexCoordinatorFileBodies(slug, sharedRules string) [][2]string {
	index := "# " + slug + " memory\n\n"
	if sharedRules != "" {
		index += "- [Shared owner rules](" + sharedRules + ") — read in full at takeover and before briefing a lane; record a receipt in [the shared rules record](" + studioSharedReceiptsFile + ")\n"
	}
	index += "- [Project](PROJECT.md) — goal and working agreement\n" +
		"- [Coordinator takeover](coordinator-takeover.md) — the Current block names the coordinator\n" +
		"- [Work](coordinator/WORK.md) — done, unverified, next\n" +
		"- [Decisions](coordinator/DECISIONS.md) — decisions and who made them\n"
	return [][2]string{
		{"MEMORY.md", index},
		{"PROJECT.md", "# Project\n\n## Stage\n\n## Goal\n\n## Working agreement\n\n### Pushing\n\n### Merging\n\n### Spending and outside changes\n\n### Privacy\n"},
		{"coordinator-takeover.md", "# Coordinator takeover\n\n## Current\n\n## Work log\n"},
		{filepath.Join("coordinator", "WORK.md"), "# Work\n\n## Done\n\n## Unverified\n\n## Next\n"},
		{filepath.Join("coordinator", "DECISIONS.md"), "# Decisions\n"},
		{studioSharedReceiptsFile, "# Shared owner rules record\n\n## Receipts\n"},
	}
}

func cortexSharedRulesLink(memDir string) string {
	paths, ok := studioSharedRulesPaths()
	if !ok {
		return ""
	}
	info, err := os.Lstat(paths.file)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	rel, err := filepath.Rel(memDir, paths.file)
	if err != nil {
		return ""
	}
	return filepath.ToSlash(rel)
}

var errCortexNestedCheckout = errors.New("the memory directory or its coordinator folder holds a Git checkout; nothing is written inside a repository")

func writeCortexCoordinatorFiles(memDir, slug string) ([]cortexCoordinatorFile, error) {
	clean := filepath.Clean(memDir)
	parent, err := filepath.EvalSymlinks(filepath.Dir(clean))
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(parent) {
		return nil, fmt.Errorf("the memory directory is not an absolute path")
	}
	resolved := filepath.Join(parent, filepath.Base(clean))
	bodies := cortexCoordinatorFileBodies(slug, cortexSharedRulesLink(resolved))
	out := make([]cortexCoordinatorFile, 0, len(bodies))
	err = writeCortexFilesPinned(filepath.Clean(resolved), "coordinator", bodies, func(name, outcome string) {
		out = append(out, cortexCoordinatorFile{Name: filepath.ToSlash(name), Outcome: outcome})
	})
	return out, err
}

func cortexFileParts(name string) (sub bool, base string) {
	dir, base := filepath.Split(name)
	return dir != "", base
}

func cortexCoordinatorFilesText(files []cortexCoordinatorFile) string {
	var created, kept []string
	for _, f := range files {
		if f.Outcome == cortexFileCreated {
			created = append(created, f.Name)
		} else {
			kept = append(kept, f.Name)
		}
	}
	var b strings.Builder
	if len(created) > 0 {
		fmt.Fprintf(&b, "Created with headings only: %s.\n", strings.Join(created, ", "))
	}
	if len(kept) > 0 {
		fmt.Fprintf(&b, "Already there, left unchanged: %s.\n", strings.Join(kept, ", "))
	}
	return b.String()
}
