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
//   - Bounded file count (default 4096), per-file size (8 MiB), total size
//     (256 MiB) and directory depth (12). memory migrate can raise each with a
//     flag, never past a fixed ceiling; a refusal names the limit and its flag.
//   - Atomic private writes: 0700 directories, 0600 files, plus a metadata-only
//     migration-manifest.json (hashes, sizes, timestamps — never file prose).

const (
	memoryMigrateManifestFile  = "migration-manifest.json"
	memoryMigrateSchema        = 1
	memoryMigrateMaxFiles      = 4096
	memoryMigrateMaxFileBytes  = 8 << 20
	memoryMigrateMaxTotalBytes = 256 << 20
	memoryMigrateMaxDepth      = 12

	// Ceilings: no flag raises a limit past these.
	memoryMigrateCeilFiles    = 65536
	memoryMigrateCeilDepth    = 32
	memoryMigrateCeilFileMiB  = 64
	memoryMigrateCeilTotalMiB = 1024
)

// migrateBounds are the limits one scan runs under. Cortex commands use the
// defaults; memory migrate can raise them with flags.
type migrateBounds struct {
	Files      int
	Depth      int
	FileBytes  int64
	TotalBytes int64
}

var defaultMigrateBounds = migrateBounds{
	Files:      memoryMigrateMaxFiles,
	Depth:      memoryMigrateMaxDepth,
	FileBytes:  memoryMigrateMaxFileBytes,
	TotalBytes: memoryMigrateMaxTotalBytes,
}

const (
	migrateBoundFiles      = "files"
	migrateBoundDepth      = "depth"
	migrateBoundFileBytes  = "file-bytes"
	migrateBoundTotalBytes = "total-bytes"
)

// migrateBoundError is a scan refused at one of its limits. Its message
// carries no path, so cortex commands can show it without --private.
type migrateBoundError struct {
	Kind  string
	Limit int64
}

func (e *migrateBoundError) Error() string {
	switch e.Kind {
	case migrateBoundFiles:
		return fmt.Sprintf("more than %d files, the file limit", e.Limit)
	case migrateBoundDepth:
		return fmt.Sprintf("directory nesting exceeds %d levels, the depth limit", e.Limit)
	case migrateBoundFileBytes:
		return fmt.Sprintf("a file exceeds %d bytes, the per-file byte bound", e.Limit)
	default:
		return fmt.Sprintf("more than %d bytes in total, the total byte bound", e.Limit)
	}
}

// Override names the memory migrate flag that raises this limit, with its
// default and ceiling.
func (e *migrateBoundError) Override() string {
	switch e.Kind {
	case migrateBoundFiles:
		return fmt.Sprintf("--max-files N (default %d, at most %d)", memoryMigrateMaxFiles, memoryMigrateCeilFiles)
	case migrateBoundDepth:
		return fmt.Sprintf("--max-depth N (default %d, at most %d)", memoryMigrateMaxDepth, memoryMigrateCeilDepth)
	case migrateBoundFileBytes:
		return fmt.Sprintf("--max-file-mib N (default %d, at most %d)", memoryMigrateMaxFileBytes>>20, memoryMigrateCeilFileMiB)
	default:
		return fmt.Sprintf("--max-total-mib N (default %d, at most %d)", memoryMigrateMaxTotalBytes>>20, memoryMigrateCeilTotalMiB)
	}
}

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
	// EarlierDefault is project-memory/<slug>, the default destination
	// before the Cortex root, when it exists. It is not written to.
	EarlierDefault string `json:"earlierDefault,omitempty"`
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
	// The default is the project's folder in the Cortex root in effect, the
	// same root every cortex command uses: its registered slug when it is
	// registered there, otherwise one derived from the folder name.
	root, err := cortexProjectsRoot()
	if err != nil {
		return "", "", err
	}
	reg, err := loadCortexRegistry(root)
	if err != nil {
		return "", "", err
	}
	slug := slugifyProjectName(filepath.Base(abs))
	if ent, ok := reg.Projects[abs]; ok {
		slug = ent.Slug
	} else {
		for repo, ent := range reg.Projects {
			if ent.Slug == slug && repo != abs {
				return "", "", fmt.Errorf("the Cortex slug %q is registered to another project; pass --to, or register this project first with looptender cortex init --slug NAME", slug)
			}
		}
	}
	dest := filepath.Join(root, slug, "memory")
	if resolved, rerr := canonicalFuturePath(dest); rerr == nil {
		dest = resolved
	}
	return dest, slug, nil
}

// legacyProjectMemoryDir is the default destination before the Cortex root:
// project-memory/<slug> in the user configuration directory. memory migrate
// only mentions it when it is there; it never writes to it unless named
// with --to.
func legacyProjectMemoryDir(slug string) string {
	p, err := userdir.Config("project-memory", slug)
	if err != nil {
		return ""
	}
	if _, err := os.Lstat(p); err != nil {
		return ""
	}
	return p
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
	if pathInForbiddenRoots(dest, roots) {
		return "", errors.New("--to must be outside loop state/configuration directories and looptender internal directories (or a project subfolder under project-memory)")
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
	if control.MemoryDirPathText(raw) != raw {
		return "", fmt.Errorf("--from %q must contain only graphic UTF-8 characters (max 1024 bytes)", control.MemoryDirPathText(raw))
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

// migrateCopyBufferBytes is the one buffer a hash or a copy streams through,
// so memory stays flat however large the files or their total are.
const migrateCopyBufferBytes = 32 << 10

// openBoundedRegularFile opens a regular file without following a symbolic
// link, refusing one that changed between the check and the open or is
// larger than maxBytes.
func openBoundedRegularFile(path string, maxBytes int64) (*os.File, os.FileInfo, error) {
	linfo, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if linfo.Mode()&fs.ModeSymlink != 0 {
		return nil, nil, fmt.Errorf("refusing symbolic link: %s", path)
	}
	if !linfo.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("refusing non-regular file: %s", path)
	}
	if linfo.Size() > maxBytes {
		return nil, nil, migrateFileTooBig(path, maxBytes)
	}
	f, err := openMigrateNoFollow(path)
	if err != nil {
		return nil, nil, err
	}
	finfo, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	if !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {
		f.Close()
		return nil, nil, fmt.Errorf("refusing path changed during open: %s", path)
	}
	if finfo.Size() > maxBytes {
		f.Close()
		return nil, nil, migrateFileTooBig(path, maxBytes)
	}
	return f, finfo, nil
}

func migrateFileTooBig(path string, maxBytes int64) error {
	return fmt.Errorf("%s: %w", path, &migrateBoundError{Kind: migrateBoundFileBytes, Limit: maxBytes})
}

// streamBounded copies at most maxBytes from f to w through one fixed
// buffer and returns the SHA-256 and length of what it copied. A file that
// grows past maxBytes while it is read is refused.
func streamBounded(w io.Writer, f *os.File, path string, maxBytes int64) (string, int64, error) {
	h := sha256.New()
	if w != nil {
		w = io.MultiWriter(w, h)
	} else {
		w = h
	}
	// Neither a LimitReader nor a MultiWriter or hash takes the shortcut
	// that would bypass the buffer.
	n, err := io.CopyBuffer(w, io.LimitReader(f, maxBytes+1), make([]byte, migrateCopyBufferBytes))
	if err != nil {
		return "", 0, err
	}
	if n > maxBytes {
		return "", 0, migrateFileTooBig(path, maxBytes)
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// hashBoundedRegularFile returns the SHA-256 and length of a regular file
// of at most maxBytes, streamed rather than held in memory.
func hashBoundedRegularFile(path string, maxBytes int64) (string, int64, os.FileInfo, error) {
	f, finfo, err := openBoundedRegularFile(path, maxBytes)
	if err != nil {
		return "", 0, nil, err
	}
	defer f.Close()
	sum, n, err := streamBounded(nil, f, path, maxBytes)
	if err != nil {
		return "", 0, nil, err
	}
	return sum, n, finfo, nil
}

// copyMigratedFile streams a scanned source file to a new private file next
// to dstPath and renames it into place, so no file is ever held in memory
// whole. The copy must have the scanned length and SHA-256: a source that
// changed after the scan is refused and nothing is put at dstPath.
func copyMigratedFile(item scannedMigrateFile, dstPath string, maxBytes int64) error {
	f, _, err := openBoundedRegularFile(item.absPath, maxBytes)
	if err != nil {
		return err
	}
	defer f.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dstPath), "."+filepath.Base(dstPath)+"-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	sum, n, err := streamBounded(tmp, f, item.absPath, maxBytes)
	if err == nil && (n != item.bytes || sum != item.sha256) {
		err = fmt.Errorf("source %s changed after it was scanned; refusing to copy it", item.rel)
	}
	if err == nil {
		err = tmp.Chmod(0o600)
	}
	if err == nil {
		err = snapshot.Sync(tmp)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return snapshot.ReplaceAtomic(name, dstPath)
}

func readDirNoFollow(dir string) ([]fs.DirEntry, error) {
	linfo, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if linfo.Mode()&fs.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing symbolic link directory: %s", dir)
	}
	if !linfo.IsDir() {
		return nil, fmt.Errorf("not a directory: %s", dir)
	}
	f, err := openMigrateNoFollow(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	finfo, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !finfo.IsDir() || !os.SameFile(linfo, finfo) {
		return nil, fmt.Errorf("refusing directory changed during open: %s", dir)
	}
	return f.ReadDir(-1)
}

func verifyMigrateRootDir(root string) (os.FileInfo, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing symbolic link destination: %s", root)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("destination is not a directory: %s", root)
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	if resolved != root {
		return nil, fmt.Errorf("refusing symbolic link on destination path: %s", root)
	}
	return info, nil
}

// verifyNoSymlinkPathUnder walks every component of rel under root using Lstat
// so a pre-existing symlinked subdirectory inside --to can never redirect reads
// or writes outside --to.
func verifyNoSymlinkPathUnder(root, rel string) error {
	if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if _, err := verifyMigrateRootDir(root); err != nil {
		return err
	}
	parts := strings.Split(rel, "/")
	cur := root
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("invalid relative path: %s", rel)
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("refusing symbolic link in destination path: %s", strings.Join(parts[:i+1], "/"))
		}
		if i < len(parts)-1 {
			if !info.IsDir() {
				return fmt.Errorf("destination path component is not a directory: %s", strings.Join(parts[:i+1], "/"))
			}
			resolved, rerr := filepath.EvalSymlinks(cur)
			if rerr != nil {
				return rerr
			}
			if resolved != cur {
				return fmt.Errorf("refusing symbolic link in destination path: %s", strings.Join(parts[:i+1], "/"))
			}
		}
	}
	return nil
}

// ensureNoSymlinkParentDir creates any missing subdirectories under root one
// component at a time while checking every component with Lstat and EvalSymlinks.
func ensureNoSymlinkParentDir(root, rel string) error {
	if _, err := verifyMigrateRootDir(root); err != nil {
		return err
	}
	parts := strings.Split(rel, "/")
	if len(parts) <= 1 {
		return nil
	}
	cur := root
	for i, part := range parts[:len(parts)-1] {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("invalid relative path: %s", rel)
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			if mkErr := os.Mkdir(cur, 0o700); mkErr != nil && !errors.Is(mkErr, fs.ErrExist) {
				return mkErr
			}
			info, err = os.Lstat(cur)
		}
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("refusing symbolic link in destination path: %s", strings.Join(parts[:i+1], "/"))
		}
		if !info.IsDir() {
			return fmt.Errorf("destination path component is not a directory: %s", strings.Join(parts[:i+1], "/"))
		}
		resolved, rerr := filepath.EvalSymlinks(cur)
		if rerr != nil {
			return rerr
		}
		if resolved != cur || !pathWithin(root, resolved) {
			return fmt.Errorf("refusing symbolic link in destination path: %s", strings.Join(parts[:i+1], "/"))
		}
	}
	return nil
}

// scanExistingDestEntries indexes existing regular files in dest by
// case-folded relative path so case-insensitive collisions (e.g. WORK.md vs
// work.md) are detected on all filesystems, and refuses any symlink inside dest.
func scanExistingDestEntries(dest string, maxDepth int) (map[string][]string, error) {
	out := map[string][]string{}
	if _, err := os.Lstat(dest); errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if _, err := verifyMigrateRootDir(dest); err != nil {
		return nil, err
	}
	var walk func(cur string, depth int) error
	walk = func(cur string, depth int) error {
		if depth > maxDepth {
			return nil
		}
		entries, err := readDirNoFollow(cur)
		if err != nil {
			return err
		}
		for _, de := range entries {
			name := de.Name()
			if name == ".DS_Store" || name == memoryMigrateManifestFile {
				continue
			}
			full := filepath.Join(cur, name)
			rel, err := filepath.Rel(dest, full)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			info, lerr := os.Lstat(full)
			if lerr != nil {
				return lerr
			}
			if info.Mode()&fs.ModeSymlink != 0 {
				return fmt.Errorf("refusing symbolic link inside destination: %s", rel)
			}
			if info.IsDir() {
				if err := walk(full, depth+1); err != nil {
					return err
				}
				continue
			}
			if info.Mode().IsRegular() {
				fk := strings.ToLower(rel)
				out[fk] = append(out[fk], rel)
			}
		}
		return nil
	}
	if err := walk(dest, 0); err != nil {
		return nil, err
	}
	for k := range out {
		sort.Strings(out[k])
	}
	return out, nil
}

func scanMigrateTree(root string, fileCount *int, totalBytes *int64, b migrateBounds) ([]scannedMigrateFile, error) {
	var out []scannedMigrateFile
	var walk func(cur string, depth int) error
	walk = func(cur string, depth int) error {
		if depth > b.Depth {
			return fmt.Errorf("under %s: %w", root, &migrateBoundError{Kind: migrateBoundDepth, Limit: int64(b.Depth)})
		}
		entries, err := readDirNoFollow(cur)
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
			if *fileCount > b.Files {
				return &migrateBoundError{Kind: migrateBoundFiles, Limit: int64(b.Files)}
			}
			hash, size, finfo, rerr := hashBoundedRegularFile(full, b.FileBytes)
			if rerr != nil {
				return rerr
			}
			*totalBytes += size
			if *totalBytes > b.TotalBytes {
				return &migrateBoundError{Kind: migrateBoundTotalBytes, Limit: b.TotalBytes}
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
				bytes:   size,
				modTime: finfo.ModTime().UTC(),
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

type migrateFromListFlag []string

func (f *migrateFromListFlag) String() string { return strings.Join(*f, ",") }
func (f *migrateFromListFlag) Set(v string) error {
	*f = append(*f, v)
	return nil
}

func memoryMigrateCommand(e env, args []string, nowFn func() time.Time) int {
	fl := flag.NewFlagSet("memory migrate", flag.ContinueOnError)
	fl.SetOutput(e.stderr)
	var fromDirs migrateFromListFlag
	fl.Var(&fromDirs, "from", "existing private source directory to migrate from (repeatable)")
	toDir := fl.String("to", "", "private destination directory outside any Git checkout (defaults to <Cortex root>/<project-slug>/memory)")
	projectDir := fl.String("project", "", "project directory used to derive <project-slug> when --to is omitted")
	dryRun := fl.Bool("dry-run", false, "preview files, hashes, sizes, and conflicts without writing anything")
	asJSON := fl.Bool("json", false, "machine-readable JSON report")
	conflictPolicy := fl.String("conflict-policy", "fail", "how to handle differing files with the same name: fail (default) or skip")
	maxFiles := fl.Int("max-files", memoryMigrateMaxFiles, fmt.Sprintf("refuse when the sources hold more files than this (at most %d)", memoryMigrateCeilFiles))
	maxDepth := fl.Int("max-depth", memoryMigrateMaxDepth, fmt.Sprintf("refuse when folders nest deeper than this (at most %d)", memoryMigrateCeilDepth))
	maxFileMiB := fl.Int("max-file-mib", memoryMigrateMaxFileBytes>>20, fmt.Sprintf("refuse when one file is larger than this many MiB (at most %d)", memoryMigrateCeilFileMiB))
	maxTotalMiB := fl.Int("max-total-mib", memoryMigrateMaxTotalBytes>>20, fmt.Sprintf("refuse when the files total more than this many MiB (at most %d)", memoryMigrateCeilTotalMiB))
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fl.NArg() != 0 || len(fromDirs) == 0 {
		e.errf("usage: looptender memory migrate --from DIR [--from DIR...] [--to DIR] [--project DIR] [--dry-run] [--conflict-policy fail|skip] [--max-files N] [--max-depth N] [--max-file-mib N] [--max-total-mib N] [--json]")
		return exitUsage
	}
	if *conflictPolicy != "fail" && *conflictPolicy != "skip" {
		e.errf("memory migrate: --conflict-policy must be fail or skip")
		return exitUsage
	}
	for _, lim := range []struct {
		name     string
		val, max int
	}{
		{"--max-files", *maxFiles, memoryMigrateCeilFiles},
		{"--max-depth", *maxDepth, memoryMigrateCeilDepth},
		{"--max-file-mib", *maxFileMiB, memoryMigrateCeilFileMiB},
		{"--max-total-mib", *maxTotalMiB, memoryMigrateCeilTotalMiB},
	} {
		if lim.val < 1 || lim.val > lim.max {
			e.errf("memory migrate: %s must be between 1 and %d", lim.name, lim.max)
			return exitUsage
		}
	}
	bounds := migrateBounds{Files: *maxFiles, Depth: *maxDepth, FileBytes: int64(*maxFileMiB) << 20, TotalBytes: int64(*maxTotalMiB) << 20}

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
	earlierDefault := ""
	if dest == "" {
		var err error
		dest, projectSlug, err = defaultProjectMemoryDir(*projectDir)
		if err != nil {
			e.errf("memory migrate: cannot determine default destination: %v", err)
			return exitFailed
		}
		earlierDefault = legacyProjectMemoryDir(projectSlug)
	} else {
		projectSlug = slugifyProjectName(filepath.Base(dest))
	}
	dest, err := validateMigrateDestination(dest, sources)
	if err != nil {
		e.errf("memory migrate: %v", err)
		return exitUsage
	}

	// Scan all sources, keying by case-folded relative path so case-colliding
	// names (e.g. WORK.md vs work.md) never silently overwrite on case-insensitive
	// filesystems (macOS APFS / Windows NTFS).
	fileCount := 0
	var totalBytes int64
	byFold := map[string]scannedMigrateFile{}
	var conflicts []memoryMigrateConflict
	conflictFolds := map[string]bool{}
	for _, src := range sources {
		items, serr := scanMigrateTree(src, &fileCount, &totalBytes, bounds)
		if serr != nil {
			var be *migrateBoundError
			if errors.As(serr, &be) {
				e.errf("memory migrate: refused, nothing was written: %v. Raise the limit with %s.", serr, be.Override())
				return exitFailed
			}
			e.errf("memory migrate: %v", serr)
			return exitFailed
		}
		for _, it := range items {
			fk := strings.ToLower(it.rel)
			if prev, exists := byFold[fk]; exists {
				if prev.sha256 == it.sha256 {
					continue // identical duplicate across sources
				}
				conflictFolds[fk] = true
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
			byFold[fk] = it
		}
	}

	// Scan existing destination (if present) for symlinks and case-folded collisions.
	destByFold, derr := scanExistingDestEntries(dest, bounds.Depth)
	if derr != nil {
		e.errf("memory migrate: %v", derr)
		return exitFailed
	}

	foldKeys := make([]string, 0, len(byFold))
	for fk := range byFold {
		foldKeys = append(foldKeys, fk)
	}
	sort.Strings(foldKeys)

	entries := make([]memoryMigrateFileEntry, 0, len(foldKeys))
	toWrite := make([]scannedMigrateFile, 0, len(foldKeys))
	for _, fk := range foldKeys {
		item := byFold[fk]
		rel := item.rel
		if conflictFolds[fk] {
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
		if verr := verifyNoSymlinkPathUnder(dest, rel); verr != nil {
			e.errf("memory migrate: %v", verr)
			return exitFailed
		}
		// Check any case-folded match already in dest (catches both exact match
		// and WORK.md vs work.md collisions on all filesystems).
		var existingRels []string
		if matches := destByFold[fk]; len(matches) > 0 {
			existingRels = matches
		} else if _, lerr := os.Lstat(filepath.Join(dest, filepath.FromSlash(rel))); lerr == nil {
			existingRels = []string{rel}
		} else if !errors.Is(lerr, fs.ErrNotExist) {
			e.errf("memory migrate: cannot examine destination %s: %v", rel, lerr)
			return exitFailed
		}
		if len(existingRels) > 0 {
			allIdentical := true
			for _, exRel := range existingRels {
				if verr := verifyNoSymlinkPathUnder(dest, exRel); verr != nil {
					e.errf("memory migrate: %v", verr)
					return exitFailed
				}
				dstPath := filepath.Join(dest, filepath.FromSlash(exRel))
				dstHash, _, dstInfo, rerr := hashBoundedRegularFile(dstPath, bounds.FileBytes)
				if rerr != nil {
					e.errf("memory migrate: destination entry %s: %v", exRel, rerr)
					return exitFailed
				}
				if dstHash != item.sha256 {
					allIdentical = false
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
				}
			}
			if allIdentical {
				entries = append(entries, memoryMigrateFileEntry{
					RelativePath:  rel,
					Source:        item.source,
					SHA256:        item.sha256,
					Bytes:         item.bytes,
					SourceModTime: item.modTime,
					Action:        "already_present",
				})
			} else {
				entries = append(entries, memoryMigrateFileEntry{
					RelativePath:  rel,
					Source:        item.source,
					SHA256:        item.sha256,
					Bytes:         item.bytes,
					SourceModTime: item.modTime,
					Action:        "skip_conflict",
				})
			}
			continue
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
		EarlierDefault: earlierDefault,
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

	// Apply mode: re-verify destination ancestors, create private 0700 root,
	// chmod via verified file descriptor (no path-based symlink TOCTOU), and
	// walk every subdirectory component with Lstat before atomic 0600 writes.
	if canon, cerr := canonicalFuturePath(dest); cerr != nil || canon != dest {
		e.errf("memory migrate: destination path changed or contains a symbolic link")
		return exitFailed
	}
	if err := os.MkdirAll(dest, 0o700); err != nil {
		e.errf("memory migrate: create destination: %v", err)
		return exitFailed
	}
	destInfo, err := verifyMigrateRootDir(dest)
	if err != nil {
		e.errf("memory migrate: %v", err)
		return exitFailed
	}
	if df, derr := openMigrateNoFollow(dest); derr == nil {
		if dfInfo, serr := df.Stat(); serr == nil && dfInfo.IsDir() && os.SameFile(destInfo, dfInfo) {
			_ = df.Chmod(0o700)
		}
		_ = df.Close()
	} else {
		e.errf("memory migrate: open destination: %v", derr)
		return exitFailed
	}
	manifestPath := filepath.Join(dest, memoryMigrateManifestFile)
	if info, lerr := os.Lstat(manifestPath); lerr == nil {
		if info.Mode()&fs.ModeSymlink != 0 || !info.Mode().IsRegular() {
			e.errf("memory migrate: refusing non-regular or symbolic-link manifest at %s", manifestPath)
			return exitFailed
		}
	} else if !errors.Is(lerr, fs.ErrNotExist) {
		e.errf("memory migrate: cannot examine manifest path: %v", lerr)
		return exitFailed
	}
	for _, item := range toWrite {
		if err := ensureNoSymlinkParentDir(dest, item.rel); err != nil {
			e.errf("memory migrate: %v", err)
			return exitFailed
		}
		dstPath := filepath.Join(dest, filepath.FromSlash(item.rel))
		if info, lerr := os.Lstat(dstPath); lerr == nil {
			if info.Mode()&fs.ModeSymlink != 0 {
				e.errf("memory migrate: refusing symbolic link at destination %s", item.rel)
				return exitFailed
			}
			e.errf("memory migrate: destination %s appeared concurrently; refusing to overwrite", item.rel)
			return exitFailed
		} else if !errors.Is(lerr, fs.ErrNotExist) {
			e.errf("memory migrate: cannot examine destination %s: %v", item.rel, lerr)
			return exitFailed
		}
		if err := copyMigratedFile(item, dstPath, bounds.FileBytes); err != nil {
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
	if _, err := verifyMigrateRootDir(dest); err != nil {
		e.errf("memory migrate: %v", err)
		return exitFailed
	}
	if info, lerr := os.Lstat(manifestPath); lerr == nil {
		if info.Mode()&fs.ModeSymlink != 0 || !info.Mode().IsRegular() {
			e.errf("memory migrate: refusing non-regular or symbolic-link manifest at %s", manifestPath)
			return exitFailed
		}
	} else if !errors.Is(lerr, fs.ErrNotExist) {
		e.errf("memory migrate: cannot examine manifest path: %v", lerr)
		return exitFailed
	}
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
	if r.EarlierDefault != "" {
		fmt.Fprintf(e.stdout, "Note: %s, the earlier default destination, exists and is not used; pass --to to migrate there instead.\n", r.EarlierDefault)
	}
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
