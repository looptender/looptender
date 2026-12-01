package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/userdir"
)

// Explicit, operator-invoked `looptender memory migrate` command. It is NEVER
// invoked by tick, daemon, or supervision. It consolidates private project
// memory files from one or more explicit source directories (for example,
// provider-specific login memory folders or legacy per-thread folders) into
// one private project-scoped directory outside every Git checkout.
//
// Invariants:
//   - No silent overwrites: conflicting files with different SHA-256 digests
//     are flagged explicitly; default `--conflict-policy fail` writes nothing
//     when any conflict exists.
//   - No symlinks followed on source or destination paths.
//   - Bounded file count (256), per-file size (2 MiB), total size (16 MiB),
//     and directory depth (4).
//   - Atomic private writes: 0700 directories, 0600 files, plus a metadata-only
//     migration-manifest.json (hashes, sizes, timestamps — never file prose).

const (
	memoryMigrateManifestFile  = "migration-manifest.json"
	memoryMigrateSchema        = 1
	memoryMigrateMaxFiles      = 256
	memoryMigrateMaxFileBytes  = 2 << 20
	memoryMigrateMaxTotalBytes = 16 << 20
	memoryMigrateMaxDepth      = 4
)

type memoryMigrateFileEntry struct {
	RelativePath  string    `json:"relativePath"`
	Source        string    `json:"source,omitempty"`
	SHA256        string    `json:"sha256"`
	Bytes         int64     `json:"bytes"`
	SourceModTime time.Time `json:"sourceModTime"`
	Action        string    `json:"action"` // copy, already_present, skip_conflict
}

type memoryMigrateConflict struct {
	RelativePath  string    `json:"relativePath"`
	Kind          string    `json:"kind"` // source_conflict, destination_conflict
	FirstSource   string    `json:"firstSource"`
	FirstSHA256   string    `json:"firstSha256"`
	FirstBytes    int64     `json:"firstBytes"`
	FirstModTime  time.Time `json:"firstModTime"`
	SecondSource  string    `json:"secondSource"`
	SecondSHA256  string    `json:"secondSha256"`
	SecondBytes   int64     `json:"secondBytes"`
	SecondModTime time.Time `json:"secondModTime"`
}

type memoryMigrateNextFlags struct {
	MemoryDir       string `json:"memoryDir"`
	DecisionsRecord string `json:"decisionsRecord,omitempty"`
	MemoryWork      string `json:"memoryWork,omitempty"`
	MemoryWorkID    string `json:"memoryWorkId,omitempty"`
}

type memoryMigrateReport struct {
	SchemaVersion  int                      `json:"schemaVersion"`
	DryRun         bool                     `json:"dryRun"`
	Outcome        string                   `json:"outcome"` // preview, conflicts, migrated
	Sources        []string                 `json:"sources"`
	Destination    string                   `json:"destination"`
	ConflictPolicy string                   `json:"conflictPolicy"`
	Entries        []memoryMigrateFileEntry `json:"entries"`
	Conflicts      []memoryMigrateConflict  `json:"conflicts"`
	ManifestPath   string                   `json:"manifestPath,omitempty"`
	NextFlags      memoryMigrateNextFlags   `json:"nextFlags"`
}

type memoryMigrateManifest struct {
	SchemaVersion  int                      `json:"schemaVersion"`
	MigratedAt     time.Time                `json:"migratedAt"`
	Sources        []string                 `json:"sources"`
	Destination    string                   `json:"destination"`
	ConflictPolicy string                   `json:"conflictPolicy"`
	Entries        []memoryMigrateFileEntry `json:"entries"`
	Conflicts      []memoryMigrateConflict  `json:"conflicts,omitempty"`
}

type scannedMigrateFile struct {
	rel     string
	source  string
	absPath string
	sha256  string
	bytes   int64
	modTime time.Time
	data    []byte
}

func slugifyProjectName(raw string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 48 {
			break
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return "project"
	}
	return s
}

func defaultProjectMemoryDir(projectFlag string) (string, string, error) {
	proj := strings.TrimSpace(projectFlag)
	if proj == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", "", err
		}
		proj = cwd
	}
	abs, err := filepath.Abs(proj)
	if err != nil {
		return "", "", err
	}
	if resolved, rerr := filepath.EvalSymlinks(abs); rerr == nil {
		abs = resolved
	}
	slug := slugifyProjectName(filepath.Base(abs))
	dest, err := userdir.Config("project-memory", slug)
	if err != nil {
		return "", "", err
	}
	if parent := filepath.Dir(dest); parent != "" {
		if r, err := filepath.EvalSymlinks(parent); err == nil {
			dest = filepath.Join(r, filepath.Base(dest))
		}
	}
	return dest, slug, nil
}

func validateMigrateDestination(dest string, sources []string) (string, error) {
	if !filepath.IsAbs(dest) || filepath.Clean(dest) != dest {
		return "", errors.New("--to must be an absolute, clean path with no . or .. parts")
	}
	if control.MemoryDirPathText(dest) != dest {
		return "", errors.New("--to must contain only graphic UTF-8 characters (max 1024 bytes)")
	}
	// Resolve existing ancestors so no symlink can hide a Git checkout or forbidden dir.
	canon, err := canonicalFuturePath(dest)
	if err != nil {
		return "", fmt.Errorf("--to path could not be resolved: %w", err)
	}
	if canon != dest {
		return "", fmt.Errorf("--to contains a symbolic link on its path; pass the resolved path %s", canon)
	}
	if info, lerr := os.Lstat(dest); lerr == nil {
		if info.Mode()&fs.ModeSymlink != 0 {
			return "", errors.New("--to must not be a symbolic link")
		}
		if !info.IsDir() {
			return "", errors.New("--to exists and is not a directory")
		}
	} else if !errors.Is(lerr, fs.ErrNotExist) {
		return "", fmt.Errorf("--to could not be examined: %w", lerr)
	}
	// Check ancestors for Git worktrees or loop state directories.
	for cur := dest; ; cur = filepath.Dir(cur) {
		if _, err := os.Lstat(filepath.Join(cur, ".git")); err == nil {
			return "", errors.New("--to must be outside every Git checkout")
		}
		for _, marker := range []string{control.FileName, "state.json"} {
			if _, err := os.Lstat(filepath.Join(cur, marker)); err == nil {
				return "", errors.New("--to must be outside every loop's state directory")
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
	}
	roots := memoryDirForbiddenRootsFor("", "")
	if control.MemoryDirUnder(dest, roots) {
		return "", errors.New("--to must be outside loop state/configuration directories and looptender internal directories")
	}
	if cfgHome, err := userdir.Config(); err == nil {
		if r, rerr := filepath.EvalSymlinks(cfgHome); rerr == nil {
			cfgHome = r
		}
		if filepath.Clean(dest) == filepath.Clean(cfgHome) {
			return "", errors.New("--to must be a dedicated project folder, not looptender's config root")
		}
	}
	if pmBase, err := projectMemoryBaseDir(); err == nil {
		if r, rerr := filepath.EvalSymlinks(pmBase); rerr == nil {
			pmBase = r
		}
		if filepath.Clean(dest) == filepath.Clean(pmBase) {
			return "", errors.New("--to must be a project-specific subfolder under project-memory, not the shared root")
		}
	}
	for _, src := range sources {
		if pathWithin(src, dest) || pathWithin(dest, src) {
			return "", errors.New("--to must not equal or overlap any --from source directory")
		}
	}
	return dest, nil
}

func validateMigrateSource(raw string) (string, error) {
	if !filepath.IsAbs(raw) || filepath.Clean(raw) != raw {
		return "", fmt.Errorf("--from %q must be an absolute, clean path", raw)
	}
	info, err := os.Lstat(raw)
	if err != nil {
		return "", fmt.Errorf("--from %q: %w", raw, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return "", fmt.Errorf("--from %q must not be a symbolic link", raw)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("--from %q is not a directory", raw)
	}
	resolved, err := filepath.EvalSymlinks(raw)
	if err != nil {
		return "", fmt.Errorf("--from %q could not be resolved: %w", raw, err)
	}
	if resolved != raw {
		return "", fmt.Errorf("--from %q contains a symbolic link on its path; pass the resolved path %s", raw, resolved)
	}
	return raw, nil
}

func readBoundedRegularFile(path string) ([]byte, string, os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, "", nil, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil, "", nil, fmt.Errorf("refusing symbolic link: %s", path)
	}
	if !info.Mode().IsRegular() {
		return nil, "", nil, fmt.Errorf("refusing non-regular file: %s", path)
	}
	if info.Size() > memoryMigrateMaxFileBytes {
		return nil, "", nil, fmt.Errorf("file exceeds %d byte bound: %s", memoryMigrateMaxFileBytes, path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, "", nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, memoryMigrateMaxFileBytes+1))
	if err != nil {
		return nil, "", nil, err
	}
	if int64(len(data)) > memoryMigrateMaxFileBytes {
		return nil, "", nil, fmt.Errorf("file exceeds %d byte bound: %s", memoryMigrateMaxFileBytes, path)
	}
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:]), info, nil
}

func scanMigrateTree(root string, readData bool, fileCount *int, totalBytes *int64) ([]scannedMigrateFile, error) {
	var out []scannedMigrateFile
	var walk func(cur string, depth int) error
	walk = func(cur string, depth int) error {
		if depth > memoryMigrateMaxDepth {
			return fmt.Errorf("directory nesting exceeds %d levels under %s", memoryMigrateMaxDepth, root)
		}
		entries, err := os.ReadDir(cur)
		if err != nil {
			return err
		}
		for _, de := range entries {
			name := de.Name()
			if name == ".DS_Store" || name == memoryMigrateManifestFile {
				continue
			}
			full := filepath.Join(cur, name)
			info, lerr := os.Lstat(full)
			if lerr != nil {
				return lerr
			}
			if info.Mode()&fs.ModeSymlink != 0 {
				return fmt.Errorf("refusing symbolic link inside %s: %s", root, name)
			}
			if info.IsDir() {
				if err := walk(full, depth+1); err != nil {
					return err
				}
				continue
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("refusing non-regular entry inside %s: %s", root, name)
			}
			*fileCount++
			if *fileCount > memoryMigrateMaxFiles {
				return fmt.Errorf("migration exceeds %d file bound", memoryMigrateMaxFiles)
			}
			data, hash, finfo, rerr := readBoundedRegularFile(full)
			if rerr != nil {
				return rerr
			}
			*totalBytes += int64(len(data))
			if *totalBytes > memoryMigrateMaxTotalBytes {
				return fmt.Errorf("migration exceeds %d byte total bound", memoryMigrateMaxTotalBytes)
			}
			rel, err := filepath.Rel(root, full)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			item := scannedMigrateFile{
				rel:     rel,
				source:  root,
				absPath: full,
				sha256:  hash,
				bytes:   int64(len(data)),
				modTime: finfo.ModTime().UTC(),
			}
			if readData {
				item.data = data
			}
			out = append(out, item)
		}
		return nil
	}
	if err := walk(root, 0); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].rel < out[j].rel })
	return out, nil
}

func memoryMigrateCommand(e env, args []string, nowFn func() time.Time) int {
	fl := flag.NewFlagSet("memory migrate", flag.ContinueOnError)
	fl.SetOutput(e.stderr)
	var fromDirs stringListFlag
	fl.Var(&fromDirs, "from", "existing private source directory to migrate from (repeatable)")
	toDir := fl.String("to", "", "private destination directory outside any Git checkout (defaults to user config project-memory/<project-slug>)")
	projectDir := fl.String("project", "", "project directory used to derive <project-slug> when --to is omitted")
	dryRun := fl.Bool("dry-run", false, "preview files, hashes, sizes, and conflicts without writing anything")
	asJSON := fl.Bool("json", false, "machine-readable JSON report")
	conflictPolicy := fl.String("conflict-policy", "fail", "how to handle differing files with the same name: fail (default) or skip")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fl.NArg() != 0 || len(fromDirs) == 0 {
		e.errf("usage: looptender memory migrate --from DIR [--from DIR...] [--to DIR] [--project DIR] [--dry-run] [--conflict-policy fail|skip] [--json]")
		return exitUsage
	}
	if *conflictPolicy != "fail" && *conflictPolicy != "skip" {
		e.errf("memory migrate: --conflict-policy must be fail or skip")
		return exitUsage
	}

	sources := make([]string, 0, len(fromDirs))
	seenSrc := map[string]bool{}
	for _, raw := range fromDirs {
		src, err := validateMigrateSource(raw)
		if err != nil {
			e.errf("memory migrate: %v", err)
			return exitUsage
		}
		if seenSrc[src] {
			continue
		}
		seenSrc[src] = true
		sources = append(sources, src)
	}

	dest := strings.TrimSpace(*toDir)
	projectSlug := ""
	if dest == "" {
		var err error
		dest, projectSlug, err = defaultProjectMemoryDir(*projectDir)
		if err != nil {
			e.errf("memory migrate: cannot determine default destination: %v", err)
			return exitFailed
		}
	} else {
		projectSlug = slugifyProjectName(filepath.Base(dest))
	}
	dest, err := validateMigrateDestination(dest, sources)
	if err != nil {
		e.errf("memory migrate: %v", err)
		return exitUsage
	}

	// Scan all sources.
	fileCount := 0
	var totalBytes int64
	byRel := map[string]scannedMigrateFile{}
	var conflicts []memoryMigrateConflict
	conflictRels := map[string]bool{}
	for _, src := range sources {
		items, serr := scanMigrateTree(src, !*dryRun, &fileCount, &totalBytes)
		if serr != nil {
			e.errf("memory migrate: %v", serr)
			return exitFailed
		}
		for _, it := range items {
			if prev, exists := byRel[it.rel]; exists {
				if prev.sha256 == it.sha256 {
					continue // identical duplicate across sources
				}
				conflictRels[it.rel] = true
				conflicts = append(conflicts, memoryMigrateConflict{
					RelativePath:  it.rel,
					Kind:          "source_conflict",
					FirstSource:   prev.source,
					FirstSHA256:   prev.sha256,
					FirstBytes:    prev.bytes,
					FirstModTime:  prev.modTime,
					SecondSource:  it.source,
					SecondSHA256:  it.sha256,
					SecondBytes:   it.bytes,
					SecondModTime: it.modTime,
				})
				continue
			}
			byRel[it.rel] = it
		}
	}

	// Check existing files in destination (if destination already exists).
	rels := make([]string, 0, len(byRel))
	for rel := range byRel {
		rels = append(rels, rel)
	}
	sort.Strings(rels)

	entries := make([]memoryMigrateFileEntry, 0, len(rels))
	toWrite := make([]scannedMigrateFile, 0, len(rels))
	for _, rel := range rels {
		item := byRel[rel]
		if conflictRels[rel] {
			entries = append(entries, memoryMigrateFileEntry{
				RelativePath:  rel,
				Source:        item.source,
				SHA256:        item.sha256,
				Bytes:         item.bytes,
				SourceModTime: item.modTime,
				Action:        "skip_conflict",
			})
			continue
		}
		dstPath := filepath.Join(dest, filepath.FromSlash(rel))
		if _, lerr := os.Lstat(dstPath); lerr == nil {
			_, dstHash, dstInfo, rerr := readBoundedRegularFile(dstPath)
			if rerr != nil {
				e.errf("memory migrate: destination entry %s: %v", rel, rerr)
				return exitFailed
			}
			if dstHash == item.sha256 {
				entries = append(entries, memoryMigrateFileEntry{
					RelativePath:  rel,
					Source:        item.source,
					SHA256:        item.sha256,
					Bytes:         item.bytes,
					SourceModTime: item.modTime,
					Action:        "already_present",
				})
				continue
			}
			conflicts = append(conflicts, memoryMigrateConflict{
				RelativePath:  rel,
				Kind:          "destination_conflict",
				FirstSource:   dest,
				FirstSHA256:   dstHash,
				FirstBytes:    dstInfo.Size(),
				FirstModTime:  dstInfo.ModTime().UTC(),
				SecondSource:  item.source,
				SecondSHA256:  item.sha256,
				SecondBytes:   item.bytes,
				SecondModTime: item.modTime,
			})
			entries = append(entries, memoryMigrateFileEntry{
				RelativePath:  rel,
				Source:        item.source,
				SHA256:        item.sha256,
				Bytes:         item.bytes,
				SourceModTime: item.modTime,
				Action:        "skip_conflict",
			})
			continue
		} else if !errors.Is(lerr, fs.ErrNotExist) {
			e.errf("memory migrate: cannot examine destination %s: %v", rel, lerr)
			return exitFailed
		}
		entries = append(entries, memoryMigrateFileEntry{
			RelativePath:  rel,
			Source:        item.source,
			SHA256:        item.sha256,
			Bytes:         item.bytes,
			SourceModTime: item.modTime,
			Action:        "copy",
		})
		toWrite = append(toWrite, item)
	}

	next := nextFlagsForMigratedMemory(dest, projectSlug, entries)
	report := memoryMigrateReport{
		SchemaVersion:  memoryMigrateSchema,
		DryRun:         *dryRun,
		Outcome:        "preview",
		Sources:        sources,
		Destination:    dest,
		ConflictPolicy: *conflictPolicy,
		Entries:        entries,
		Conflicts:      conflicts,
		NextFlags:      next,
	}

	if len(conflicts) > 0 && *conflictPolicy == "fail" {
		report.Outcome = "conflicts"
		writeMemoryMigrateOutput(e, report, *asJSON)
		if *dryRun {
			return exitOK
		}
		return exitFailed
	}

	if *dryRun {
		writeMemoryMigrateOutput(e, report, *asJSON)
		return exitOK
	}

	// Apply mode: create private 0700 destination and copy atomically (0600).
	if err := os.MkdirAll(dest, 0o700); err != nil {
		e.errf("memory migrate: create destination: %v", err)
		return exitFailed
	}
	_ = os.Chmod(dest, 0o700)
	for _, item := range toWrite {
		dstPath := filepath.Join(dest, filepath.FromSlash(item.rel))
		parent := filepath.Dir(dstPath)
		if err := os.MkdirAll(parent, 0o700); err != nil {
			e.errf("memory migrate: create directory for %s: %v", item.rel, err)
			return exitFailed
		}
		if info, lerr := os.Lstat(dstPath); lerr == nil && info.Mode()&fs.ModeSymlink != 0 {
			e.errf("memory migrate: refusing symbolic link at destination %s", item.rel)
			return exitFailed
		}
		if err := snapshot.WriteFileAtomic(dstPath, item.data, 0o600, true); err != nil {
			e.errf("memory migrate: write %s: %v", item.rel, err)
			return exitFailed
		}
	}

	manifest := memoryMigrateManifest{
		SchemaVersion:  memoryMigrateSchema,
		MigratedAt:     nowFn().UTC(),
		Sources:        sources,
		Destination:    dest,
		ConflictPolicy: *conflictPolicy,
		Entries:        entries,
		Conflicts:      conflicts,
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		e.errf("memory migrate: encode manifest: %v", err)
		return exitFailed
	}
	manifestPath := filepath.Join(dest, memoryMigrateManifestFile)
	if err := snapshot.WriteFileAtomic(manifestPath, append(manifestBytes, '\n'), 0o600, true); err != nil {
		e.errf("memory migrate: write manifest: %v", err)
		return exitFailed
	}
	report.Outcome = "migrated"
	report.ManifestPath = manifestPath
	writeMemoryMigrateOutput(e, report, *asJSON)
	return exitOK
}

func nextFlagsForMigratedMemory(dest, projectSlug string, entries []memoryMigrateFileEntry) memoryMigrateNextFlags {
	next := memoryMigrateNextFlags{MemoryDir: dest}
	for _, ent := range entries {
		base := strings.ToLower(filepath.Base(ent.RelativePath))
		if next.DecisionsRecord == "" && (base == "decisions.md" || base == "ledger.md") {
			next.DecisionsRecord = filepath.Join(dest, filepath.FromSlash(ent.RelativePath))
		}
		if next.MemoryWork == "" && base == "work.md" {
			next.MemoryWork = filepath.Join(dest, filepath.FromSlash(ent.RelativePath))
			next.MemoryWorkID = strings.ReplaceAll(projectSlug, "-", "_") + "_work"
		}
	}
	return next
}

func writeMemoryMigrateOutput(e env, r memoryMigrateReport, asJSON bool) {
	if asJSON {
		_ = json.NewEncoder(e.stdout).Encode(r)
		return
	}
	mode := "Migrated"
	if r.DryRun {
		mode = "Dry run (no files written)"
	} else if r.Outcome == "conflicts" {
		mode = "Refused due to conflicts (no files written)"
	}
	fmt.Fprintf(e.stdout, "%s\nDestination: %s\nFiles considered: %d; conflicts: %d\n", mode, r.Destination, len(r.Entries), len(r.Conflicts))
	for _, ent := range r.Entries {
		fmt.Fprintf(e.stdout, "  [%s] %s (%d bytes, sha256=%s)\n", ent.Action, ent.RelativePath, ent.Bytes, ent.SHA256[:12])
	}
	for _, c := range r.Conflicts {
		fmt.Fprintf(e.stdout, "  CONFLICT (%s) %s: %s (sha256=%s) vs %s (sha256=%s)\n", c.Kind, c.RelativePath, c.FirstSource, c.FirstSHA256[:12], c.SecondSource, c.SecondSHA256[:12])
	}
	if r.ManifestPath != "" {
		fmt.Fprintf(e.stdout, "Manifest: %s\n", r.ManifestPath)
	}
	fmt.Fprintln(e.stdout, "Next step flags:")
	fmt.Fprintf(e.stdout, "  --memory-dir %s\n", commandQuote(r.NextFlags.MemoryDir))
	if r.NextFlags.DecisionsRecord != "" {
		fmt.Fprintf(e.stdout, "  --decisions-record %s\n", commandQuote(r.NextFlags.DecisionsRecord))
	}
	if r.NextFlags.MemoryWork != "" {
		fmt.Fprintf(e.stdout, "  --memory-work %s --memory-work-id %s\n", commandQuote(r.NextFlags.MemoryWork), commandQuote(r.NextFlags.MemoryWorkID))
	}
}
