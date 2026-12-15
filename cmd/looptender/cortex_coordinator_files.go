package main

import (
	"errors"
	"fmt"
	"io/fs"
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

func writeCortexCoordinatorFiles(memDir, slug string) ([]cortexCoordinatorFile, error) {
	info, err := os.Lstat(memDir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("the memory directory is not a directory")
	}
	sub := filepath.Join(memDir, "coordinator")
	if err := os.Mkdir(sub, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	if info, err := os.Lstat(sub); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("coordinator in the memory directory is not a directory")
	}
	var out []cortexCoordinatorFile
	for _, f := range cortexCoordinatorFileBodies(slug, cortexSharedRulesLink(memDir)) {
		outcome, err := createCortexFileOnce(filepath.Join(memDir, f[0]), f[1])
		if err != nil {
			return out, fmt.Errorf("%s: %w", filepath.ToSlash(f[0]), err)
		}
		out = append(out, cortexCoordinatorFile{Name: filepath.ToSlash(f[0]), Outcome: outcome})
	}
	return out, nil
}

func createCortexFileOnce(path, body string) (string, error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return cortexFileKept, nil
	}
	if err != nil {
		return "", err
	}
	_, werr := file.WriteString(body)
	cerr := file.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(path)
		return "", errors.Join(werr, cerr)
	}
	return cortexFileCreated, nil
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
