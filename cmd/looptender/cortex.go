package main

import (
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

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/cortexsync"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/userdir"
)

// Explicit, operator-invoked `looptender cortex` commands (`init`, `status`,
// `link`, `unlink`). These commands are NEVER invoked by ticks, daemons, or
// supervision. Supervision continues to read only lstat metadata on a loop's
// `memory-dir.json` pointer and never opens memory files or reads
// `projects/registry.json`.

const (
	cortexSchemaVersion    = 1
	cortexRegistryFileName = "registry.json"
	cortexRegistryMaxBytes = 1 << 20
	// cortexProjectsLock serializes load-modify-save updates to
	// projects/registry.json. Listed in migrateLockNames (migrate.go).
	cortexProjectsLock = "cortex-projects"
)

// cortexSafeError carries a fixed, path-free message safe to display even when
// --private is not set.
type cortexSafeError struct {
	msg string
}

func (e cortexSafeError) Error() string { return e.msg }

func safeErr(format string, args ...any) error {
	return cortexSafeError{msg: fmt.Sprintf(format, args...)}
}

var errCortexSlugConflict = errors.New("cortex slug conflict")

func formatCortexErr(err error, private bool, fallback string) string {
	if err == nil {
		return ""
	}
	if private {
		return err.Error()
	}
	if errors.Is(err, lock.ErrHeld) {
		return "projects registry is being changed by another command; try again"
	}
	var se cortexSafeError
	if errors.As(err, &se) {
		return se.msg
	}
	var be *migrateBoundError
	if errors.As(err, &be) {
		return "refused: " + be.Error() + "; cortex commands use memory migrate's default limits"
	}
	if errors.Is(err, errDecisionsNotOwner) {
		return errDecisionsNotOwner.Error()
	}
	if errors.Is(err, control.ErrMemoryDirUnreadable) {
		return control.ErrMemoryDirUnreadable.Error()
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "symbolic link"):
		return "refused symbolic link"
	case strings.Contains(msg, "non-regular"):
		return "refused non-regular file"
	case strings.Contains(msg, "changed during open"):
		return "entry changed during scan"
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	case errors.Is(err, fs.ErrNotExist):
		return "path does not exist"
	}
	if fallback != "" {
		return fallback
	}
	return "operation failed"
}

const (
	cortexTargetLinked          = "linked"
	cortexTargetUnlinkedEmpty   = "unlinked_empty"
	cortexTargetUnlinkedData    = "unlinked_data"
	cortexTargetDivergedSymlink = "diverged_symlink"
	cortexTargetUnsupported     = "unsupported"
)

type cortexProjectEntry struct {
	Slug      string    `json:"slug"`
	RepoPath  string    `json:"repoPath"`
	MemoryDir string    `json:"memoryDir"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type cortexRegistry struct {
	SchemaVersion int                           `json:"schemaVersion"`
	Projects      map[string]cortexProjectEntry `json:"projects"`
}

type cortexResolvedProject struct {
	ProjectsBase string
	RegistryPath string
	RepoPath     string
	Slug         string
	MemoryDir    string
	Registered   bool
	Registry     cortexRegistry
}

type cortexCanonicalView struct {
	State     string    `json:"state"`
	Reason    string    `json:"reason,omitempty"`
	ChangedAt time.Time `json:"changedAt,omitzero"`
	Path      string    `json:"path,omitempty"`
}

type cortexTarget struct {
	ID               string
	Kind             string
	Label            string
	AccountID        string
	ConfigRoot       string
	ConfigRootExists bool
	ProjectDir       string
	Path             string
	TargetExists     bool
	State            string
	Reason           string
	SymlinkTarget    string
}

type cortexTargetView struct {
	ID               string `json:"id"`
	Kind             string `json:"kind"`
	Label            string `json:"label"`
	AccountID        string `json:"accountId,omitempty"`
	ConfigRootExists bool   `json:"configRootExists"`
	State            string `json:"state"`
	Reason           string `json:"reason,omitempty"`
	Path             string `json:"path,omitempty"`
	SymlinkTarget    string `json:"symlinkTarget,omitempty"`
}

type cortexLoop struct {
	ID             string
	Loop           string
	ConfigPath     string
	StateDir       string
	Config         *config.Config
	MemoryDirState string // bound, bound_other, unbound, unavailable
}

type cortexLoopView struct {
	ID             string `json:"id"`
	Loop           string `json:"loop"`
	MemoryDirState string `json:"memoryDirState"`
	ConfigPath     string `json:"configPath,omitempty"`
	StateDir       string `json:"stateDir,omitempty"`
}

type cortexInitReport struct {
	SchemaVersion int                 `json:"schemaVersion"`
	Operation     string              `json:"operation"`
	Outcome       string              `json:"outcome"` // initialized, already_initialized
	Slug          string              `json:"slug"`
	Canonical     cortexCanonicalView `json:"canonical"`
	RepoPath      string              `json:"repoPath,omitempty"`
	RegistryPath  string              `json:"registryPath,omitempty"`
}

type cortexStatusReport struct {
	SchemaVersion int                 `json:"schemaVersion"`
	Operation     string              `json:"operation"`
	Slug          string              `json:"slug"`
	Registered    bool                `json:"registered"`
	Canonical     cortexCanonicalView `json:"canonical"`
	Targets       []cortexTargetView  `json:"targets"`
	Loops         []cortexLoopView    `json:"loops"`
	RepoPath      string              `json:"repoPath,omitempty"`
	RegistryPath  string              `json:"registryPath,omitempty"`
}

type cortexLinkFileEntry struct {
	RelativePath  string    `json:"relativePath"`
	SourceID      string    `json:"sourceId,omitempty"`
	SourcePath    string    `json:"sourcePath,omitempty"`
	SHA256        string    `json:"sha256"`
	Bytes         int64     `json:"bytes"`
	SourceModTime time.Time `json:"sourceModTime"`
	Action        string    `json:"action"` // copy, already_present, skip_conflict
}

type cortexLinkConflict struct {
	RelativePath  string    `json:"relativePath"`
	Kind          string    `json:"kind"` // source_conflict, destination_conflict
	FirstSource   string    `json:"firstSource"`
	FirstPath     string    `json:"firstPath,omitempty"`
	FirstSHA256   string    `json:"firstSha256"`
	FirstBytes    int64     `json:"firstBytes"`
	FirstModTime  time.Time `json:"firstModTime"`
	SecondSource  string    `json:"secondSource"`
	SecondPath    string    `json:"secondPath,omitempty"`
	SecondSHA256  string    `json:"secondSha256"`
	SecondBytes   int64     `json:"secondBytes"`
	SecondModTime time.Time `json:"secondModTime"`
}

type cortexLinkTargetAction struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	Label         string `json:"label"`
	AccountID     string `json:"accountId,omitempty"`
	PriorState    string `json:"priorState"`
	Action        string `json:"action"` // link, backup_and_link, already_linked, skip_missing_root, skip_diverged, skip_unsupported, failed
	Reason        string `json:"reason,omitempty"`
	BackupName    string `json:"backupName,omitempty"`
	Path          string `json:"path,omitempty"`
	BackupPath    string `json:"backupPath,omitempty"`
	SymlinkTarget string `json:"symlinkTarget,omitempty"`
}

type cortexLinkLoopAction struct {
	ID         string `json:"id"`
	Loop       string `json:"loop"`
	PriorState string `json:"priorState"`
	Action     string `json:"action"` // bind, bound, already_bound, skip_bound_other, skip_unavailable, locked, refused, failed
	Reason     string `json:"reason,omitempty"`
}

type cortexLinkReport struct {
	SchemaVersion  int                      `json:"schemaVersion"`
	Operation      string                   `json:"operation"`
	DryRun         bool                     `json:"dryRun"`
	Outcome        string                   `json:"outcome"` // preview, conflicts, linked, partial, failed
	Slug           string                   `json:"slug"`
	WillInit       bool                     `json:"willInit,omitempty"`
	Initialized    bool                     `json:"initialized,omitempty"`
	ConflictPolicy string                   `json:"conflictPolicy"`
	BindLoops      bool                     `json:"bindLoops"`
	Files          []cortexLinkFileEntry    `json:"files"`
	Conflicts      []cortexLinkConflict     `json:"conflicts"`
	Targets        []cortexLinkTargetAction `json:"targets"`
	Loops          []cortexLinkLoopAction   `json:"loops,omitempty"`
	RepoPath       string                   `json:"repoPath,omitempty"`
	MemoryDir      string                   `json:"memoryDir,omitempty"`
	ManifestPath   string                   `json:"manifestPath,omitempty"`
}

type cortexUnlinkTargetAction struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Label      string `json:"label"`
	AccountID  string `json:"accountId,omitempty"`
	PriorState string `json:"priorState"`
	Action     string `json:"action"` // unlink, unlinked, skip, failed
	Reason     string `json:"reason,omitempty"`
	Files      int    `json:"files,omitempty"`
	Path       string `json:"path,omitempty"`
}

type cortexUnlinkReport struct {
	SchemaVersion int                        `json:"schemaVersion"`
	Operation     string                     `json:"operation"`
	DryRun        bool                       `json:"dryRun"`
	Outcome       string                     `json:"outcome"` // preview, unlinked, partial, failed, nothing_to_do
	Slug          string                     `json:"slug"`
	FileCount     int                        `json:"fileCount"`
	Targets       []cortexUnlinkTargetAction `json:"targets"`
	RepoPath      string                     `json:"repoPath,omitempty"`
	MemoryDir     string                     `json:"memoryDir,omitempty"`
}

type cortexManifestReport struct {
	SchemaVersion int                 `json:"schemaVersion"`
	Operation     string              `json:"operation"`
	Slug          string              `json:"slug"`
	Manifest      cortexsync.Manifest `json:"manifest"`
	RepoPath      string              `json:"repoPath,omitempty"`
	MemoryDir     string              `json:"memoryDir,omitempty"`
}

func cortexCommand(e env, args []string) int {
	return cortexCommandWithClock(e, args, time.Now)
}

func cortexCommandWithClock(e env, args []string, nowFn func() time.Time) int {
	if len(args) == 0 {
		e.errf("usage: looptender cortex init|status|link|unlink|manifest [--project DIR] [--slug NAME] [--private] [--json]\n       looptender cortex records --file FILE [--private] [--json] [--format summary|handoff|packet] [--scope SCOPE ...] [--max-bytes N]\n       looptender cortex skills inventory [--user=false] [--project DIR] [--private] [--json]\n       looptender cortex recall [-c looptender.yaml] [--query TEXT] [--max-bytes N] [--mcp]\n       " + cortexDedupeUsage[len("usage: "):] + "\n       " + cortexLessonUsage[len("usage: "):] + "\n       " + cortexDueUsage[len("usage: "):] + "\n       looptender cortex obligation resolve|defer [-c looptender.yaml] --id ID ...\n       looptender cortex usage enable|disable|status|report|hook|hook-settings ...\n       looptender cortex check-turn [--text TEXT | --text-file FILE|-] [--message TEXT | --message-file FILE|-] --since RFC3339 [-c looptender.yaml | --project DIR | --slug NAME] [--json]\n       looptender cortex check-turn --hook claude-code-stop [-c looptender.yaml | --project DIR | --slug NAME]\n       looptender cortex hook print claude-code [-c looptender.yaml | --slug NAME]\n       " + cortexAuditUsage[len("usage: "):])
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "skills":
		return cortexSkillsCommand(e, rest)
	case "records":
		return cortexRecordsCommand(e, rest)
	case "recall":
		return cortexRecallCommand(e, rest)
	case "dedupe":
		return cortexDedupeCommand(e, rest)
	case "lesson":
		return cortexLessonCommand(e, rest)
	case "due":
		return cortexDueCommand(e, rest)
	case "obligation":
		return cortexObligationCommand(e, rest)
	case "usage":
		return cortexUsageCommand(e, rest, nowFn)
	case "check-turn":
		return cortexCheckTurnCommand(e, rest)
	case "hook":
		return cortexHookCommand(e, rest)
	case "audit":
		return cortexAuditCommand(e, rest, nowFn)
	case "init":
		return cortexInitCommand(e, rest, nowFn)
	case "status":
		return cortexStatusCommand(e, rest)
	case "link":
		return cortexLinkCommand(e, rest, nowFn)
	case "unlink":
		return cortexUnlinkCommand(e, rest)
	case "manifest":
		return cortexManifestCommand(e, rest, nowFn)
	case "-h", "--help", "help":
		fmt.Fprintln(e.stdout, "usage: looptender cortex init|status|link|unlink|manifest [--project DIR] [--slug NAME] [--private] [--json]\n       looptender cortex records --file FILE [--private] [--json] [--format summary|handoff|packet] [--scope SCOPE ...] [--max-bytes N]\n       looptender cortex skills inventory [--user=false] [--project DIR] [--private] [--json]\n       looptender cortex recall [-c looptender.yaml] [--query TEXT] [--max-bytes N] [--mcp]\n       "+cortexDedupeUsage[len("usage: "):]+"\n       "+cortexLessonUsage[len("usage: "):]+"\n       "+cortexDueUsage[len("usage: "):]+"\n       looptender cortex obligation resolve|defer [-c looptender.yaml] --id ID ...\n       looptender cortex usage enable|disable|status|report|hook|hook-settings ...\n       looptender cortex check-turn [--text TEXT | --text-file FILE|-] [--message TEXT | --message-file FILE|-] --since RFC3339 [-c looptender.yaml | --project DIR | --slug NAME] [--json]\n       looptender cortex check-turn --hook claude-code-stop [-c looptender.yaml | --project DIR | --slug NAME]\n       looptender cortex hook print claude-code [-c looptender.yaml | --slug NAME]\n       "+cortexAuditUsage[len("usage: "):])
		return exitOK
	default:
		e.errf("cortex: unknown subcommand %q; use init, status, link, unlink, manifest, records, recall, dedupe, lesson, due, obligation, usage, check-turn, hook, audit, or skills", sub)
		return exitUsage
	}
}

// encodeClaudeProjectPath encodes an absolute project path using Claude Code's
// directory naming rule: every character outside [A-Za-z0-9] maps 1-to-1 to '-'.
func encodeClaudeProjectPath(repoPath string) string {
	var b strings.Builder
	b.Grow(len(repoPath))
	for _, r := range repoPath {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// resolveDirNoLeafSymlink resolves only the parent of p (so system prefix
// symlinks like /var -> /private/var resolve cleanly) while checking p itself
// with os.Lstat so a symbolic link at p is never silently followed.
func resolveDirNoLeafSymlink(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", safeErr("directory path could not be resolved")
	}
	abs = filepath.Clean(abs)
	if info, lerr := os.Lstat(abs); lerr == nil {
		if info.Mode()&fs.ModeSymlink != 0 {
			return "", safeErr("directory path is a symbolic link")
		}
		if !info.IsDir() {
			return "", safeErr("directory path is not a regular directory")
		}
	} else if !errors.Is(lerr, fs.ErrNotExist) {
		return "", safeErr("directory path could not be examined")
	}
	parent := filepath.Dir(abs)
	if parent == abs {
		return abs, nil
	}
	resolvedParent, err := canonicalFuturePath(parent)
	if err != nil {
		return "", safeErr("parent directory could not be resolved")
	}
	resolved := filepath.Join(resolvedParent, filepath.Base(abs))
	if info, lerr := os.Lstat(resolved); lerr == nil {
		if info.Mode()&fs.ModeSymlink != 0 {
			return "", safeErr("directory path is a symbolic link")
		}
		if !info.IsDir() {
			return "", safeErr("directory path is not a regular directory")
		}
	} else if !errors.Is(lerr, fs.ErrNotExist) {
		return "", safeErr("directory path could not be examined")
	}
	return resolved, nil
}

// resolvePathKeepLeaf resolves only the parent of rawPath so leaf symlinks
// (such as a symlinked ~/.claude) are preserved for os.Lstat inspection rather
// than silently followed.
func resolvePathKeepLeaf(rawPath string) (string, error) {
	abs, err := filepath.Abs(rawPath)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	parent := filepath.Dir(abs)
	if parent == abs {
		return abs, nil
	}
	resolvedParent, err := canonicalFuturePath(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolvedParent, filepath.Base(abs)), nil
}

// cortexProjectsRoot is the Cortex root in effect (see chooseCortexRoot),
// validated: neither it nor its parent may be a symbolic link, and it must
// be outside every Git checkout.
func cortexProjectsRoot() (string, error) {
	choice, err := chooseCortexRoot()
	if err != nil {
		return "", err
	}
	resolvedParent, err := resolveDirNoLeafSymlink(filepath.Dir(choice.Path))
	if err != nil {
		return "", safeErr("configuration directory is a symbolic link or not a regular directory")
	}
	projectsRaw := filepath.Join(resolvedParent, filepath.Base(choice.Path))
	resolved, err := resolveDirNoLeafSymlink(projectsRaw)
	if err != nil {
		return "", safeErr("projects directory is a symbolic link or not a regular directory")
	}
	for cur := resolved; ; cur = filepath.Dir(cur) {
		if _, err := os.Lstat(filepath.Join(cur, ".git")); err == nil {
			return "", safeErr("projects registry directory must be outside every Git checkout")
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
	}
	return resolved, nil
}

func loadCortexRegistry(projectsBase string) (cortexRegistry, error) {
	empty := cortexRegistry{
		SchemaVersion: cortexSchemaVersion,
		Projects:      map[string]cortexProjectEntry{},
	}
	if info, err := os.Lstat(projectsBase); err == nil {
		if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
			return empty, safeErr("projects directory is not a regular directory")
		}
		if resolved, rerr := filepath.EvalSymlinks(projectsBase); rerr != nil || resolved != projectsBase {
			return empty, safeErr("projects directory contains a symbolic link")
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return empty, safeErr("projects directory could not be examined")
	} else {
		return empty, nil
	}

	regPath := filepath.Join(projectsBase, cortexRegistryFileName)
	linfo, err := os.Lstat(regPath)
	if errors.Is(err, fs.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, safeErr("projects registry could not be examined")
	}
	if linfo.Mode()&fs.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
		return empty, safeErr("projects registry must be a regular non-symlink file")
	}
	if linfo.Size() > cortexRegistryMaxBytes {
		return empty, safeErr("projects registry exceeds size limit")
	}
	f, err := openMigrateNoFollow(regPath)
	if err != nil {
		return empty, safeErr("projects registry could not be opened")
	}
	defer f.Close()
	finfo, err := f.Stat()
	if err != nil {
		return empty, safeErr("projects registry could not be examined")
	}
	if !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) || finfo.Size() > cortexRegistryMaxBytes {
		return empty, safeErr("projects registry changed during read or is invalid")
	}
	raw, err := io.ReadAll(io.LimitReader(f, cortexRegistryMaxBytes+1))
	if err != nil || len(raw) > cortexRegistryMaxBytes {
		return empty, safeErr("projects registry could not be read within bounds")
	}
	var reg cortexRegistry
	if err := json.Unmarshal(raw, &reg); err != nil {
		return empty, safeErr("projects registry is malformed")
	}
	if reg.SchemaVersion != cortexSchemaVersion {
		return empty, safeErr("unsupported projects registry schemaVersion %d", reg.SchemaVersion)
	}
	if reg.Projects == nil {
		reg.Projects = map[string]cortexProjectEntry{}
	}
	seenSlugs := map[string]bool{}
	for k, ent := range reg.Projects {
		if !control.ValidCortexSlug(ent.Slug) || !filepath.IsAbs(k) || k != filepath.Clean(k) || ent.RepoPath != k || !filepath.IsAbs(ent.MemoryDir) {
			return empty, safeErr("projects registry contains an invalid project entry")
		}
		if seenSlugs[ent.Slug] {
			return empty, safeErr("projects registry contains duplicate project slugs")
		}
		seenSlugs[ent.Slug] = true
	}
	return reg, nil
}

func saveCortexRegistry(projectsBase string, reg cortexRegistry) error {
	if err := ensureCortexPrivateDir(projectsBase); err != nil {
		return err
	}
	regPath := filepath.Join(projectsBase, cortexRegistryFileName)
	if info, err := os.Lstat(regPath); err == nil {
		if info.Mode()&fs.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return safeErr("refusing non-regular or symbolic-link projects registry")
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return safeErr("projects registry could not be examined")
	}
	reg.SchemaVersion = cortexSchemaVersion
	if reg.Projects == nil {
		reg.Projects = map[string]cortexProjectEntry{}
	}
	raw, err := json.MarshalIndent(reg, "", "  ")
	if err != nil {
		return safeErr("projects registry could not be encoded")
	}
	if err := snapshot.WriteFileAtomic(regPath, append(raw, '\n'), 0o600, true); err != nil {
		return fmt.Errorf("write projects registry: %w", err)
	}
	return nil
}

func ensureCortexPrivateDir(dir string) error {
	resolved, err := resolveDirNoLeafSymlink(dir)
	if err != nil {
		return err
	}
	if resolved != dir {
		return safeErr("directory path contains a symbolic link")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if _, err := verifyMigrateRootDir(dir); err != nil {
		return safeErr("directory is a symbolic link or not a regular directory")
	}
	return cortexChmodDirNoFollow(dir, 0o700)
}

func ensureCortexMemoryDir(projectsBase, slug string) (string, error) {
	if !control.ValidCortexSlug(slug) {
		return "", safeErr("invalid project slug")
	}
	if err := ensureCortexPrivateDir(projectsBase); err != nil {
		return "", err
	}
	slugDir := filepath.Join(projectsBase, slug)
	if err := ensureCortexPrivateDir(slugDir); err != nil {
		return "", err
	}
	memDir := filepath.Join(slugDir, "memory")
	if err := ensureCortexPrivateDir(memDir); err != nil {
		return "", err
	}
	if _, err := checkMemoryDirPath(memDir, memoryDirForbiddenRootsFor("", "")); err != nil {
		return "", safeErr("%s", err.Error())
	}
	return memDir, nil
}

func resolveCortexRepoPath(raw string) (string, error) {
	proj := strings.TrimSpace(raw)
	if proj == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", safeErr("cannot determine working directory")
		}
		proj = cwd
	}
	abs, err := filepath.Abs(proj)
	if err != nil {
		return "", safeErr("cannot resolve project directory")
	}
	info, err := os.Stat(abs)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", safeErr("project directory does not exist")
		}
		if errors.Is(err, fs.ErrPermission) {
			return "", safeErr("project directory is not accessible")
		}
		return "", safeErr("project directory is unavailable")
	}
	if !info.IsDir() {
		return "", safeErr("project path is not a directory")
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", safeErr("project directory could not be resolved")
	}
	resolved = filepath.Clean(resolved)
	if control.MemoryDirPathText(resolved) != resolved {
		return "", safeErr("project path must contain only graphic UTF-8 characters (max 1024 bytes)")
	}
	// Refuse project paths inside looptender's own config/state directories.
	if cfgDir, err := userdir.Config(); err == nil {
		if c, cerr := canonicalFuturePath(cfgDir); cerr == nil {
			if pathWithin(c, resolved) {
				return "", safeErr("project directory must be outside looptender's configuration directory")
			}
		}
	}
	if stDir, err := userdir.State(); err == nil {
		if c, cerr := canonicalFuturePath(stDir); cerr == nil {
			if pathWithin(c, resolved) {
				return "", safeErr("project directory must be outside looptender's state directory")
			}
		}
	}
	for cur, depth := resolved, 0; depth < 256; depth++ {
		for _, marker := range []string{control.FileName, "state.json"} {
			if _, err := os.Lstat(filepath.Join(cur, marker)); err == nil {
				return "", safeErr("project directory must be outside any loop's state directory")
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return resolved, nil
}

// lookupCortexForRepos performs a read-only lookup in the user's Cortex
// projects registry matching any tracked repository path against registered
// projects. It refuses symlinked config/projects roots via cortexProjectsRoot.
//
// Return values:
//   - matched != nil, nil: exactly one Cortex project matched (even if multiple
//     repo entries resolve to the same slug); projectsBase is the validated
//     projects root directory.
//   - matched == nil, len(ambiguousSlugs) > 1, nil: tracked repos matched more
//     than one distinct Cortex slug (sorted for deterministic reporting).
//   - matched == nil, nil, nil: no registry exists or no tracked repo matched.
//   - err != nil: the projects root or registry.json exists but is unreadable,
//     corrupt, or symlinked (always safe/path-free via cortexSafeError).
func lookupCortexForRepos(repos []string) (matched *cortexProjectEntry, projectsBase string, ambiguousSlugs []string, err error) {
	if len(repos) == 0 {
		return nil, "", nil, nil
	}
	projectsBase, err = cortexProjectsRoot()
	if err != nil {
		return nil, "", nil, err
	}
	reg, err := loadCortexRegistry(projectsBase)
	if err != nil {
		return nil, projectsBase, nil, err
	}
	if len(reg.Projects) == 0 {
		return nil, projectsBase, nil, nil
	}
	bySlug := map[string]cortexProjectEntry{}
	for _, raw := range repos {
		canon, ok := canonicalizeRepoForCortexMatch(raw)
		if !ok {
			continue
		}
		if ent, exists := reg.Projects[canon]; exists {
			bySlug[ent.Slug] = ent
		}
	}
	switch len(bySlug) {
	case 0:
		return nil, projectsBase, nil, nil
	case 1:
		for _, ent := range bySlug {
			cp := ent
			return &cp, projectsBase, nil, nil
		}
	default:
		slugs := make([]string, 0, len(bySlug))
		for s := range bySlug {
			slugs = append(slugs, s)
		}
		sort.Strings(slugs)
		return nil, projectsBase, slugs, nil
	}
	return nil, projectsBase, nil, nil
}

// canonicalizeRepoForCortexMatch resolves a tracked repository path the same
// way resolveCortexRepoPath does (cleaning and resolving symlinks) without
// mutating anything on disk.
func canonicalizeRepoForCortexMatch(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	if resolved, err := resolveCortexRepoPath(trimmed); err == nil {
		return resolved, true
	}
	if canon, err := canonicalFuturePath(trimmed); err == nil && filepath.IsAbs(canon) {
		return filepath.Clean(canon), true
	}
	return "", false
}

func resolveCortexProject(projectFlag string, projectVisited bool, slugFlag string, slugVisited bool) (cortexResolvedProject, error) {
	projectsBase, err := cortexProjectsRoot()
	if err != nil {
		return cortexResolvedProject{}, err
	}
	reg, err := loadCortexRegistry(projectsBase)
	if err != nil {
		return cortexResolvedProject{}, err
	}
	regPath := filepath.Join(projectsBase, cortexRegistryFileName)

	trimmedSlug := strings.TrimSpace(slugFlag)
	if slugVisited && !control.ValidCortexSlug(trimmedSlug) {
		return cortexResolvedProject{}, safeErr("--slug must match [a-z0-9][a-z0-9-]{0,47}")
	}

	// If --slug is specified without --project and is already registered,
	// resolve the registered project directly so operators can query or manage
	// a project by slug from any directory.
	if !projectVisited && slugVisited {
		for _, ent := range reg.Projects {
			if ent.Slug == trimmedSlug {
				memDir := filepath.Join(projectsBase, ent.Slug, "memory")
				return cortexResolvedProject{
					ProjectsBase: projectsBase,
					RegistryPath: regPath,
					RepoPath:     ent.RepoPath,
					Slug:         ent.Slug,
					MemoryDir:    memDir,
					Registered:   true,
					Registry:     reg,
				}, nil
			}
		}
	}

	repoPath, err := resolveCortexRepoPath(projectFlag)
	if err != nil {
		return cortexResolvedProject{}, err
	}

	if ent, exists := reg.Projects[repoPath]; exists {
		if slugVisited && trimmedSlug != ent.Slug {
			return cortexResolvedProject{}, safeErr("project is already registered under slug %q; cannot rebind to %q", ent.Slug, trimmedSlug)
		}
		memDir := filepath.Join(projectsBase, ent.Slug, "memory")
		return cortexResolvedProject{
			ProjectsBase: projectsBase,
			RegistryPath: regPath,
			RepoPath:     repoPath,
			Slug:         ent.Slug,
			MemoryDir:    memDir,
			Registered:   true,
			Registry:     reg,
		}, nil
	}

	slug := trimmedSlug
	if !slugVisited {
		slug = slugifyProjectName(filepath.Base(repoPath))
	}
	if !control.ValidCortexSlug(slug) {
		return cortexResolvedProject{}, safeErr("derived slug is invalid; pass --slug matching [a-z0-9][a-z0-9-]{0,47}")
	}
	for existingRepo, ent := range reg.Projects {
		if ent.Slug == slug && existingRepo != repoPath {
			return cortexResolvedProject{}, safeErr("slug %q is already bound to another project; choose a distinct --slug", slug)
		}
	}
	memDir := filepath.Join(projectsBase, slug, "memory")
	return cortexResolvedProject{
		ProjectsBase: projectsBase,
		RegistryPath: regPath,
		RepoPath:     repoPath,
		Slug:         slug,
		MemoryDir:    memDir,
		Registered:   false,
		Registry:     reg,
	}, nil
}

func observeCortexCanonical(memoryDir string, private bool) cortexCanonicalView {
	o := observeMemoryDir(memoryDir, memoryDirForbiddenRootsFor("", ""))
	v := cortexCanonicalView{
		State:  o.State,
		Reason: o.Reason,
	}
	if o.State == control.MemoryDirPresent {
		v.ChangedAt = o.Stamp.ModTime
	}
	if private {
		v.Path = memoryDir
	}
	return v
}

func inspectCortexTarget(id, label, accountID, configRoot, encoded, canonicalDir string) cortexTarget {
	projDir := filepath.Join(configRoot, "projects", encoded)
	targetPath := filepath.Join(projDir, "memory")
	t := cortexTarget{
		ID:         id,
		Kind:       "claude-code",
		Label:      label,
		AccountID:  accountID,
		ConfigRoot: configRoot,
		ProjectDir: projDir,
		Path:       targetPath,
	}

	rootInfo, err := os.Lstat(configRoot)
	if errors.Is(err, fs.ErrNotExist) {
		t.ConfigRootExists = false
		t.State = cortexTargetUnlinkedEmpty
		return t
	}
	if err != nil {
		t.State = cortexTargetUnsupported
		t.Reason = "config directory could not be examined"
		return t
	}
	if rootInfo.Mode()&fs.ModeSymlink != 0 {
		t.State = cortexTargetUnsupported
		t.Reason = "config directory is a symbolic link"
		return t
	}
	if !rootInfo.IsDir() {
		t.State = cortexTargetUnsupported
		t.Reason = "config directory is not a regular directory"
		return t
	}
	t.ConfigRootExists = true

	// Verify intermediate directories (projects/ and projects/<encoded>/) are not symlinks or non-dirs.
	for _, parent := range []string{filepath.Join(configRoot, "projects"), projDir} {
		pinfo, perr := os.Lstat(parent)
		if errors.Is(perr, fs.ErrNotExist) {
			t.State = cortexTargetUnlinkedEmpty
			return t
		}
		if perr != nil {
			t.State = cortexTargetUnsupported
			t.Reason = "parent directory could not be examined"
			return t
		}
		if pinfo.Mode()&fs.ModeSymlink != 0 || !pinfo.IsDir() {
			t.State = cortexTargetUnsupported
			t.Reason = "parent path is a symbolic link or not a directory"
			return t
		}
	}

	info, err := os.Lstat(targetPath)
	if errors.Is(err, fs.ErrNotExist) {
		t.State = cortexTargetUnlinkedEmpty
		return t
	}
	if err != nil {
		t.State = cortexTargetUnsupported
		t.Reason = "memory path could not be examined"
		return t
	}
	t.TargetExists = true
	if info.Mode()&fs.ModeSymlink != 0 {
		rawLink, rerr := os.Readlink(targetPath)
		if rerr != nil {
			t.State = cortexTargetUnsupported
			t.Reason = "symbolic link could not be read"
			return t
		}
		t.SymlinkTarget = rawLink
		if symlinkPointsTo(targetPath, rawLink, canonicalDir) {
			t.State = cortexTargetLinked
		} else {
			t.State = cortexTargetDivergedSymlink
			t.Reason = "symbolic link points to another location"
		}
		return t
	}
	if !info.IsDir() {
		t.State = cortexTargetUnsupported
		t.Reason = "memory path is not a directory"
		return t
	}
	entries, err := readDirNoFollow(targetPath)
	if err != nil {
		t.State = cortexTargetUnsupported
		t.Reason = "memory directory could not be inspected"
		return t
	}
	if len(entries) == 0 {
		t.State = cortexTargetUnlinkedEmpty
	} else {
		t.State = cortexTargetUnlinkedData
	}
	return t
}

func symlinkPointsTo(linkPath, rawTarget, canonicalDir string) bool {
	canonWanted, err := canonicalFuturePath(canonicalDir)
	if err != nil {
		canonWanted = filepath.Clean(canonicalDir)
	}
	if resolved, rerr := filepath.EvalSymlinks(linkPath); rerr == nil && filepath.Clean(resolved) == filepath.Clean(canonWanted) {
		return true
	}
	candidate := rawTarget
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(filepath.Dir(linkPath), candidate)
	}
	if resolved, cerr := canonicalFuturePath(candidate); cerr == nil && filepath.Clean(resolved) == filepath.Clean(canonWanted) {
		return true
	}
	return filepath.Clean(candidate) == filepath.Clean(canonWanted)
}

func discoverCortexTargets(repoPath, canonicalDir string) []cortexTarget {
	return discoverCortexTargetsWithAccountsDir(repoPath, canonicalDir, "")
}

func discoverCortexTargetsWithAccountsDir(repoPath, canonicalDir, accountsDir string) []cortexTarget {
	encoded := encodeClaudeProjectPath(repoPath)
	seenRoots := map[string]bool{}
	var targets []cortexTarget

	add := func(id, label, accountID, rawRoot string) {
		rootPath, err := resolvePathKeepLeaf(rawRoot)
		if err != nil {
			return
		}
		rootPath = filepath.Clean(rootPath)
		if seenRoots[rootPath] {
			return
		}
		seenRoots[rootPath] = true
		targets = append(targets, inspectCortexTarget(id, label, accountID, rootPath, encoded, canonicalDir))
	}

	// 1. Default Claude Code config directory (<home>/.claude).
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		add("claude-default", "Claude Code (default)", "", filepath.Join(home, ".claude"))
	}

	// 2. Configured claude-code accounts with Mode == "explicit_directory".
	if accDir, err := accountsDirectory(accountsDir); err == nil {
		if file, lerr := accounts.Load(accDir); lerr == nil {
			for _, ent := range file.Entries {
				if ent.Provider != "claude-code" || ent.Mode != "explicit_directory" {
					continue
				}
				dir := strings.TrimSpace(ent.Directory)
				if dir == "" || !filepath.IsAbs(dir) {
					continue
				}
				info, serr := os.Lstat(dir)
				if serr != nil || info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
					continue
				}
				resolved, rerr := resolveDirNoLeafSymlink(dir)
				if rerr != nil || strings.TrimSpace(resolved) == "" {
					continue
				}
				label := ent.Label
				if label == "" {
					label = ent.ID
				}
				add("claude-account:"+ent.ID, label, ent.ID, resolved)
			}
		}
	}

	return targets
}

func discoverCortexLoops(repoPath, canonicalDir string) []cortexLoop {
	seenStates := map[string]bool{}
	var loops []cortexLoop
	for _, regDir := range registriesUnderBothNames() {
		f, err := registry.Load(regDir)
		if err != nil {
			continue
		}
		for _, ent := range f.Entries {
			stateKey := canonDir(ent.StateDir)
			if seenStates[stateKey] {
				continue
			}
			seenStates[stateKey] = true
			cfg, err := config.Load(ent.ConfigPath)
			if err != nil {
				continue
			}
			matched := false
			for _, r := range cfg.Loop.Progress.Repositories {
				if p, perr := canonicalFuturePath(r); perr == nil && filepath.Clean(p) == filepath.Clean(repoPath) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
			binding := inspectLoopMemoryDirBinding(ent.StateDir, canonicalDir)
			loops = append(loops, cortexLoop{
				ID:             ent.ID,
				Loop:           ent.Loop,
				ConfigPath:     ent.ConfigPath,
				StateDir:       ent.StateDir,
				Config:         cfg,
				MemoryDirState: binding,
			})
		}
	}
	sort.Slice(loops, func(i, j int) bool {
		if loops[i].Loop != loops[j].Loop {
			return loops[i].Loop < loops[j].Loop
		}
		return loops[i].ID < loops[j].ID
	})
	return loops
}

func ensureParentDirsNoFollow(root, targetParent string) error {
	if _, err := verifyMigrateRootDir(root); err != nil {
		return err
	}
	rel, err := filepath.Rel(root, targetParent)
	if err != nil || rel == "." {
		return err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return safeErr("target parent is outside config root")
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	cur := root
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return safeErr("invalid path component")
		}
		cur = filepath.Join(cur, part)
		info, lerr := os.Lstat(cur)
		if errors.Is(lerr, fs.ErrNotExist) {
			if mkErr := os.Mkdir(cur, 0o700); mkErr != nil && !errors.Is(mkErr, fs.ErrExist) {
				return mkErr
			}
			info, lerr = os.Lstat(cur)
		}
		if lerr != nil {
			return lerr
		}
		if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
			return safeErr("refusing symbolic link or non-directory on target path")
		}
		if resolved, rerr := filepath.EvalSymlinks(cur); rerr != nil || resolved != cur {
			return safeErr("refusing symbolic link on target path")
		}
	}
	return nil
}

func chooseCortexBackupPath(parentDir string, now time.Time) (string, string, error) {
	base := "memory.bak-" + now.UTC().Format("20060102-150405")
	for attempt := 1; attempt <= 999; attempt++ {
		name := base
		if attempt > 1 {
			name = fmt.Sprintf("%s-%d", base, attempt)
		}
		candidate := filepath.Join(parentDir, name)
		_, err := os.Lstat(candidate)
		if errors.Is(err, fs.ErrNotExist) {
			return candidate, name, nil
		}
		if err != nil {
			return "", "", err
		}
	}
	return "", "", safeErr("could not find an unused backup directory name")
}

func registerCortexProject(proj cortexResolvedProject, slugVisited bool, explicitSlug string, now time.Time) (string, bool, error) {
	if err := ensureCortexPrivateDir(proj.ProjectsBase); err != nil {
		return "", false, err
	}
	held, err := lock.AcquireNamed(proj.ProjectsBase, cortexProjectsLock)
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			return "", false, lock.ErrHeld
		}
		return "", false, safeErr("projects registry lock could not be taken")
	}
	defer held.Release()

	// Reload registry fresh under the lock and re-verify slug ownership / collisions.
	reg, err := loadCortexRegistry(proj.ProjectsBase)
	if err != nil {
		return "", false, err
	}

	ts := now.UTC()
	if existing, exists := reg.Projects[proj.RepoPath]; exists {
		if slugVisited && explicitSlug != existing.Slug {
			return "", false, fmt.Errorf("%w: %w", errCortexSlugConflict, safeErr("project is already registered under slug %q; cannot rebind to %q", existing.Slug, explicitSlug))
		}
		memDir, err := ensureCortexMemoryDir(proj.ProjectsBase, existing.Slug)
		if err != nil {
			return "", false, err
		}
		if existing.MemoryDir == memDir {
			return memDir, false, nil
		}
		existing.MemoryDir = memDir
		existing.UpdatedAt = ts
		reg.Projects[proj.RepoPath] = existing
		if err := saveCortexRegistry(proj.ProjectsBase, reg); err != nil {
			return "", false, err
		}
		return memDir, false, nil
	}

	slug := proj.Slug
	if slugVisited {
		slug = explicitSlug
	}
	if !control.ValidCortexSlug(slug) {
		return "", false, fmt.Errorf("%w: %w", errCortexSlugConflict, safeErr("invalid project slug"))
	}
	for existingRepo, ent := range reg.Projects {
		if ent.Slug == slug && existingRepo != proj.RepoPath {
			return "", false, fmt.Errorf("%w: %w", errCortexSlugConflict, safeErr("slug %q is already bound to another project; choose a distinct --slug", slug))
		}
	}
	memDir, err := ensureCortexMemoryDir(proj.ProjectsBase, slug)
	if err != nil {
		return "", false, err
	}
	reg.Projects[proj.RepoPath] = cortexProjectEntry{
		Slug:      slug,
		RepoPath:  proj.RepoPath,
		MemoryDir: memDir,
		CreatedAt: ts,
		UpdatedAt: ts,
	}
	if err := saveCortexRegistry(proj.ProjectsBase, reg); err != nil {
		return "", false, err
	}
	return memDir, true, nil
}

// --- cortex init ---

func cortexInitCommand(e env, args []string, nowFn func() time.Time) int {
	fl := flag.NewFlagSet("cortex init", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	project := fl.String("project", "", "project directory (defaults to working directory)")
	slug := fl.String("slug", "", "explicit project slug ([a-z0-9][a-z0-9-]{0,47})")
	private := fl.Bool("private", false, "include private filesystem paths in output")
	asJSON := fl.Bool("json", false, "machine-readable JSON report")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fl.SetOutput(e.stdout)
			fl.PrintDefaults()
			return exitOK
		}
		e.errf("usage: looptender cortex init [--project DIR] [--slug NAME] [--private] [--json]")
		return exitUsage
	}
	if fl.NArg() != 0 {
		e.errf("usage: looptender cortex init [--project DIR] [--slug NAME] [--private] [--json]")
		return exitUsage
	}
	visited := map[string]bool{}
	fl.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	proj, err := resolveCortexProject(*project, visited["project"], *slug, visited["slug"])
	if err != nil {
		e.errf("cortex init: %s", formatCortexErr(err, *private, "project could not be resolved"))
		return exitUsage
	}
	memDir, newlyRegistered, err := registerCortexProject(proj, visited["slug"], strings.TrimSpace(*slug), nowFn())
	if err != nil {
		e.errf("cortex init: %s", formatCortexErr(err, *private, "could not initialize project memory directory"))
		if errors.Is(err, lock.ErrHeld) {
			return exitSkipped
		}
		if errors.Is(err, errCortexSlugConflict) {
			return exitUsage
		}
		return exitFailed
	}
	outcome := "already_initialized"
	if newlyRegistered {
		outcome = "initialized"
	}
	rep := cortexInitReport{
		SchemaVersion: cortexSchemaVersion,
		Operation:     "init",
		Outcome:       outcome,
		Slug:          proj.Slug,
		Canonical:     observeCortexCanonical(memDir, *private),
	}
	if *private {
		rep.RepoPath = proj.RepoPath
		rep.RegistryPath = proj.RegistryPath
	}
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(rep) != nil {
			return exitFailed
		}
		return exitOK
	}
	if outcome == "initialized" {
		fmt.Fprintf(e.stdout, "Initialized Cortex memory for project %s (%s).\n", rep.Slug, rep.Canonical.State)
	} else {
		fmt.Fprintf(e.stdout, "Cortex memory for project %s is already initialized (%s).\n", rep.Slug, rep.Canonical.State)
	}
	if *private {
		fmt.Fprintf(e.stdout, "  project: %s\n", control.MemoryDirPathText(rep.RepoPath))
		fmt.Fprintf(e.stdout, "  memory: %s\n", control.MemoryDirPathText(rep.Canonical.Path))
		fmt.Fprintf(e.stdout, "  registry: %s\n", control.MemoryDirPathText(rep.RegistryPath))
	}
	return exitOK
}

// --- cortex status ---

func cortexStatusCommand(e env, args []string) int {
	fl := flag.NewFlagSet("cortex status", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	project := fl.String("project", "", "project directory (defaults to working directory)")
	slug := fl.String("slug", "", "explicit project slug ([a-z0-9][a-z0-9-]{0,47})")
	private := fl.Bool("private", false, "include private filesystem paths in output")
	asJSON := fl.Bool("json", false, "machine-readable JSON report")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fl.SetOutput(e.stdout)
			fl.PrintDefaults()
			return exitOK
		}
		e.errf("usage: looptender cortex status [--project DIR] [--slug NAME] [--private] [--json]")
		return exitUsage
	}
	if fl.NArg() != 0 {
		e.errf("usage: looptender cortex status [--project DIR] [--slug NAME] [--private] [--json]")
		return exitUsage
	}
	visited := map[string]bool{}
	fl.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	proj, err := resolveCortexProject(*project, visited["project"], *slug, visited["slug"])
	if err != nil {
		e.errf("cortex status: %s", formatCortexErr(err, *private, "project could not be resolved"))
		return exitUsage
	}

	canonical := observeCortexCanonical(proj.MemoryDir, *private)
	rawTargets := discoverCortexTargets(proj.RepoPath, proj.MemoryDir)
	targets := make([]cortexTargetView, 0, len(rawTargets))
	for _, t := range rawTargets {
		tv := cortexTargetView{
			ID:               t.ID,
			Kind:             t.Kind,
			Label:            t.Label,
			AccountID:        t.AccountID,
			ConfigRootExists: t.ConfigRootExists,
			State:            t.State,
			Reason:           t.Reason,
		}
		if *private {
			tv.Path = t.Path
			tv.SymlinkTarget = t.SymlinkTarget
		}
		targets = append(targets, tv)
	}

	rawLoops := discoverCortexLoops(proj.RepoPath, proj.MemoryDir)
	loops := make([]cortexLoopView, 0, len(rawLoops))
	for _, l := range rawLoops {
		lv := cortexLoopView{
			ID:             l.ID,
			Loop:           l.Loop,
			MemoryDirState: l.MemoryDirState,
		}
		if *private {
			lv.ConfigPath = l.ConfigPath
			lv.StateDir = l.StateDir
		}
		loops = append(loops, lv)
	}

	rep := cortexStatusReport{
		SchemaVersion: cortexSchemaVersion,
		Operation:     "status",
		Slug:          proj.Slug,
		Registered:    proj.Registered,
		Canonical:     canonical,
		Targets:       targets,
		Loops:         loops,
	}
	if *private {
		rep.RepoPath = proj.RepoPath
		rep.RegistryPath = proj.RegistryPath
	}

	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(rep) != nil {
			return exitFailed
		}
		return exitOK
	}

	regLabel := "not registered"
	if rep.Registered {
		regLabel = "registered"
	}
	fmt.Fprintf(e.stdout, "Cortex project %s (%s)\n", rep.Slug, regLabel)
	fmt.Fprintf(e.stdout, "  canonical memory: %s", rep.Canonical.State)
	if rep.Canonical.Reason != "" {
		fmt.Fprintf(e.stdout, " (%s)", rep.Canonical.Reason)
	}
	fmt.Fprintln(e.stdout)
	if *private {
		fmt.Fprintf(e.stdout, "  project: %s\n", control.MemoryDirPathText(rep.RepoPath))
		fmt.Fprintf(e.stdout, "  memory: %s\n", control.MemoryDirPathText(rep.Canonical.Path))
	}
	fmt.Fprintf(e.stdout, "  provider targets (%d):\n", len(rep.Targets))
	for _, t := range rep.Targets {
		fmt.Fprintf(e.stdout, "    - %s [%s]: %s", t.ID, t.Label, t.State)
		if t.Reason != "" {
			fmt.Fprintf(e.stdout, " (%s)", t.Reason)
		}
		fmt.Fprintln(e.stdout)
		if *private {
			fmt.Fprintf(e.stdout, "      path: %s\n", control.MemoryDirPathText(t.Path))
			if t.SymlinkTarget != "" {
				fmt.Fprintf(e.stdout, "      symlink -> %s\n", control.MemoryDirPathText(t.SymlinkTarget))
			}
		}
	}
	fmt.Fprintf(e.stdout, "  registered loops (%d):\n", len(rep.Loops))
	for _, l := range rep.Loops {
		fmt.Fprintf(e.stdout, "    - %s (%s): %s\n", l.Loop, l.ID, l.MemoryDirState)
		if *private {
			fmt.Fprintf(e.stdout, "      config: %s\n", control.MemoryDirPathText(l.ConfigPath))
		}
	}
	return exitOK
}

// --- cortex link ---

func cortexLinkCommand(e env, args []string, nowFn func() time.Time) int {
	fl := flag.NewFlagSet("cortex link", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	project := fl.String("project", "", "project directory (defaults to working directory)")
	slug := fl.String("slug", "", "explicit project slug ([a-z0-9][a-z0-9-]{0,47})")
	dryRun := fl.Bool("dry-run", false, "preview files, backups, symlinks, and loop bindings without writing anything")
	conflictPolicy := fl.String("conflict-policy", "fail", "how to handle differing files with the same name: fail (default) or skip")
	bindLoops := fl.Bool("bind-loops", false, "bind unbound registered loops tracking this project to the canonical Cortex memory directory")
	private := fl.Bool("private", false, "include private filesystem paths in output")
	asJSON := fl.Bool("json", false, "machine-readable JSON report")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fl.SetOutput(e.stdout)
			fl.PrintDefaults()
			return exitOK
		}
		e.errf("usage: looptender cortex link [--project DIR] [--slug NAME] [--dry-run] [--conflict-policy fail|skip] [--bind-loops] [--private] [--json]")
		return exitUsage
	}
	if fl.NArg() != 0 {
		e.errf("usage: looptender cortex link [--project DIR] [--slug NAME] [--dry-run] [--conflict-policy fail|skip] [--bind-loops] [--private] [--json]")
		return exitUsage
	}
	if *conflictPolicy != "fail" && *conflictPolicy != "skip" {
		e.errf("cortex link: --conflict-policy must be fail or skip")
		return exitUsage
	}
	if !cortexSymlinksSupported() {
		e.errf("cortex link: symbolic link linking is unsupported on this platform")
		return exitFailed
	}

	visited := map[string]bool{}
	fl.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	proj, err := resolveCortexProject(*project, visited["project"], *slug, visited["slug"])
	if err != nil {
		e.errf("cortex link: %s", formatCortexErr(err, *private, "project could not be resolved"))
		return exitUsage
	}

	// Verify canonical memory dir is either missing (will be created) or valid present.
	canonObs := observeMemoryDir(proj.MemoryDir, memoryDirForbiddenRootsFor("", ""))
	if canonObs.State != control.MemoryDirPresent && canonObs.State != control.MemoryDirMissing {
		e.errf("cortex link: canonical memory directory is %s: %s", canonObs.State, canonObs.Reason)
		return exitFailed
	}

	targets := discoverCortexTargets(proj.RepoPath, proj.MemoryDir)

	// Scan all unlinked_data targets BEFORE any mutation.
	type scannedSourceItem struct {
		item     scannedMigrateFile
		sourceID string
	}
	fileCount := 0
	var totalBytes int64
	byFold := map[string]scannedSourceItem{}
	conflicts := []cortexLinkConflict{}
	conflictFolds := map[string]bool{}
	var dataSources []string

	for _, t := range targets {
		if t.State != cortexTargetUnlinkedData {
			continue
		}
		dataSources = append(dataSources, t.ID)
		items, serr := scanMigrateTree(t.Path, &fileCount, &totalBytes, defaultMigrateBounds)
		if serr != nil {
			e.errf("cortex link: scan %s: %s", t.ID, formatCortexErr(serr, *private, "source directory scan failed"))
			return exitFailed
		}
		for _, it := range items {
			fk := strings.ToLower(it.rel)
			if prev, exists := byFold[fk]; exists {
				if prev.item.sha256 == it.sha256 {
					continue
				}
				conflictFolds[fk] = true
				c := cortexLinkConflict{
					RelativePath:  it.rel,
					Kind:          "source_conflict",
					FirstSource:   prev.sourceID,
					FirstSHA256:   prev.item.sha256,
					FirstBytes:    prev.item.bytes,
					FirstModTime:  prev.item.modTime,
					SecondSource:  t.ID,
					SecondSHA256:  it.sha256,
					SecondBytes:   it.bytes,
					SecondModTime: it.modTime,
				}
				if *private {
					c.FirstPath = prev.item.source
					c.SecondPath = it.source
				}
				conflicts = append(conflicts, c)
				continue
			}
			byFold[fk] = scannedSourceItem{item: it, sourceID: t.ID}
		}
	}

	// Scan existing canonical directory for symlinks and case-folded collisions.
	destByFold, derr := scanExistingDestEntries(proj.MemoryDir, defaultMigrateBounds.Depth)
	if derr != nil {
		e.errf("cortex link: canonical memory directory check failed: %s", formatCortexErr(derr, *private, "canonical memory directory scan failed"))
		return exitFailed
	}

	foldKeys := make([]string, 0, len(byFold))
	for fk := range byFold {
		foldKeys = append(foldKeys, fk)
	}
	sort.Strings(foldKeys)

	fileEntries := make([]cortexLinkFileEntry, 0, len(foldKeys))
	toWrite := make([]scannedSourceItem, 0, len(foldKeys))
	for _, fk := range foldKeys {
		si := byFold[fk]
		item := si.item
		rel := item.rel
		if conflictFolds[fk] {
			fe := cortexLinkFileEntry{
				RelativePath:  rel,
				SourceID:      si.sourceID,
				SHA256:        item.sha256,
				Bytes:         item.bytes,
				SourceModTime: item.modTime,
				Action:        "skip_conflict",
			}
			if *private {
				fe.SourcePath = item.source
			}
			fileEntries = append(fileEntries, fe)
			continue
		}
		if verr := verifyNoSymlinkPathUnder(proj.MemoryDir, rel); verr != nil {
			e.errf("cortex link: %s", formatCortexErr(verr, *private, "canonical path check failed"))
			return exitFailed
		}
		var existingRels []string
		if matches := destByFold[fk]; len(matches) > 0 {
			existingRels = matches
		} else if _, lerr := os.Lstat(filepath.Join(proj.MemoryDir, filepath.FromSlash(rel))); lerr == nil {
			existingRels = []string{rel}
		} else if !errors.Is(lerr, fs.ErrNotExist) {
			e.errf("cortex link: cannot examine canonical file %s: %s", rel, formatCortexErr(lerr, *private, "filesystem check failed"))
			return exitFailed
		}
		if len(existingRels) > 0 {
			allIdentical := true
			for _, exRel := range existingRels {
				if verr := verifyNoSymlinkPathUnder(proj.MemoryDir, exRel); verr != nil {
					e.errf("cortex link: %s", formatCortexErr(verr, *private, "canonical path check failed"))
					return exitFailed
				}
				dstPath := filepath.Join(proj.MemoryDir, filepath.FromSlash(exRel))
				dstHash, _, dstInfo, rerr := hashBoundedRegularFile(dstPath, defaultMigrateBounds.FileBytes)
				if rerr != nil {
					e.errf("cortex link: canonical entry %s: %s", exRel, formatCortexErr(rerr, *private, "canonical file read failed"))
					return exitFailed
				}
				if dstHash != item.sha256 {
					allIdentical = false
					c := cortexLinkConflict{
						RelativePath:  rel,
						Kind:          "destination_conflict",
						FirstSource:   "canonical",
						FirstSHA256:   dstHash,
						FirstBytes:    dstInfo.Size(),
						FirstModTime:  dstInfo.ModTime().UTC(),
						SecondSource:  si.sourceID,
						SecondSHA256:  item.sha256,
						SecondBytes:   item.bytes,
						SecondModTime: item.modTime,
					}
					if *private {
						c.FirstPath = proj.MemoryDir
						c.SecondPath = item.source
					}
					conflicts = append(conflicts, c)
				}
			}
			action := "already_present"
			if !allIdentical {
				action = "skip_conflict"
			}
			fe := cortexLinkFileEntry{
				RelativePath:  rel,
				SourceID:      si.sourceID,
				SHA256:        item.sha256,
				Bytes:         item.bytes,
				SourceModTime: item.modTime,
				Action:        action,
			}
			if *private {
				fe.SourcePath = item.source
			}
			fileEntries = append(fileEntries, fe)
			continue
		}
		fe := cortexLinkFileEntry{
			RelativePath:  rel,
			SourceID:      si.sourceID,
			SHA256:        item.sha256,
			Bytes:         item.bytes,
			SourceModTime: item.modTime,
			Action:        "copy",
		}
		if *private {
			fe.SourcePath = item.source
		}
		fileEntries = append(fileEntries, fe)
		toWrite = append(toWrite, si)
	}

	// Build target plan.
	targetActions := make([]cortexLinkTargetAction, 0, len(targets))
	for _, t := range targets {
		ta := cortexLinkTargetAction{
			ID:         t.ID,
			Kind:       t.Kind,
			Label:      t.Label,
			AccountID:  t.AccountID,
			PriorState: t.State,
			Reason:     t.Reason,
		}
		if *private {
			ta.Path = t.Path
			ta.SymlinkTarget = t.SymlinkTarget
		}
		switch t.State {
		case cortexTargetLinked:
			ta.Action = "already_linked"
		case cortexTargetDivergedSymlink:
			ta.Action = "skip_diverged"
		case cortexTargetUnsupported:
			ta.Action = "skip_unsupported"
		case cortexTargetUnlinkedEmpty:
			if t.ConfigRootExists {
				ta.Action = "link"
			} else {
				ta.Action = "skip_missing_root"
				ta.Reason = "provider config directory does not exist"
			}
		case cortexTargetUnlinkedData:
			ta.Action = "backup_and_link"
		}
		targetActions = append(targetActions, ta)
	}

	// Build loop plan if --bind-loops.
	var matchedLoops []cortexLoop
	var loopActions []cortexLinkLoopAction
	if *bindLoops {
		matchedLoops = discoverCortexLoops(proj.RepoPath, proj.MemoryDir)
		loopActions = make([]cortexLinkLoopAction, 0, len(matchedLoops))
		for _, l := range matchedLoops {
			la := cortexLinkLoopAction{
				ID:         l.ID,
				Loop:       l.Loop,
				PriorState: l.MemoryDirState,
			}
			switch l.MemoryDirState {
			case "unbound":
				la.Action = "bind"
			case "bound":
				la.Action = "already_bound"
			case "bound_other":
				la.Action = "skip_bound_other"
				la.Reason = "loop is already bound to another memory directory"
			default:
				la.Action = "skip_unavailable"
				la.Reason = "memory-dir.json could not be read"
			}
			loopActions = append(loopActions, la)
		}
	}

	willInit := !proj.Registered || canonObs.State == control.MemoryDirMissing
	rep := cortexLinkReport{
		SchemaVersion:  cortexSchemaVersion,
		Operation:      "link",
		DryRun:         *dryRun,
		Outcome:        "preview",
		Slug:           proj.Slug,
		WillInit:       willInit,
		ConflictPolicy: *conflictPolicy,
		BindLoops:      *bindLoops,
		Files:          fileEntries,
		Conflicts:      conflicts,
		Targets:        targetActions,
		Loops:          loopActions,
	}
	if *private {
		rep.RepoPath = proj.RepoPath
		rep.MemoryDir = proj.MemoryDir
	}

	// Conflict gate: refuse with ZERO writes on fail policy.
	if len(conflicts) > 0 && *conflictPolicy == "fail" {
		rep.Outcome = "conflicts"
		writeCortexLinkOutput(e, rep, *private, *asJSON)
		if *dryRun {
			return exitOK
		}
		return exitFailed
	}

	if *dryRun {
		writeCortexLinkOutput(e, rep, *private, *asJSON)
		return exitOK
	}

	// Apply mode.
	now := nowFn()
	memDir, newlyRegistered, err := registerCortexProject(proj, visited["slug"], strings.TrimSpace(*slug), now)
	if err != nil {
		e.errf("cortex link: initialize canonical memory directory: %s", formatCortexErr(err, *private, "initialization failed"))
		if errors.Is(err, lock.ErrHeld) {
			return exitSkipped
		}
		if errors.Is(err, errCortexSlugConflict) {
			return exitUsage
		}
		return exitFailed
	}
	rep.Initialized = newlyRegistered || canonObs.State == control.MemoryDirMissing
	if *private {
		rep.MemoryDir = memDir
	}

	manifestPath := filepath.Join(memDir, memoryMigrateManifestFile)
	if len(toWrite) > 0 {
		if info, lerr := os.Lstat(manifestPath); lerr == nil {
			if info.Mode()&fs.ModeSymlink != 0 || !info.Mode().IsRegular() {
				e.errf("cortex link: refusing non-regular or symbolic-link manifest")
				return exitFailed
			}
		} else if !errors.Is(lerr, fs.ErrNotExist) {
			e.errf("cortex link: cannot examine manifest path: %s", formatCortexErr(lerr, *private, "filesystem check failed"))
			return exitFailed
		}
	}

	// 1. Copy non-conflicting unique files atomically into canonical Cortex dir.
	for _, si := range toWrite {
		item := si.item
		if err := ensureNoSymlinkParentDir(memDir, item.rel); err != nil {
			e.errf("cortex link: %s", formatCortexErr(err, *private, "canonical parent directory setup failed"))
			return exitFailed
		}
		dstPath := filepath.Join(memDir, filepath.FromSlash(item.rel))
		if info, lerr := os.Lstat(dstPath); lerr == nil {
			if info.Mode()&fs.ModeSymlink != 0 {
				e.errf("cortex link: refusing symbolic link at destination %s", item.rel)
				return exitFailed
			}
			e.errf("cortex link: destination %s appeared concurrently; refusing to overwrite", item.rel)
			return exitFailed
		} else if !errors.Is(lerr, fs.ErrNotExist) {
			e.errf("cortex link: cannot examine destination %s: %s", item.rel, formatCortexErr(lerr, *private, "filesystem check failed"))
			return exitFailed
		}
		if err := copyMigratedFile(item, dstPath, defaultMigrateBounds.FileBytes); err != nil {
			e.errf("cortex link: write %s: %s", item.rel, formatCortexErr(err, *private, "atomic file write failed"))
			return exitFailed
		}
	}

	// Record metadata-only migration-manifest.json when files were merged.
	if len(toWrite) > 0 {
		manifestEntries := make([]memoryMigrateFileEntry, 0, len(fileEntries))
		for _, fe := range fileEntries {
			manifestEntries = append(manifestEntries, memoryMigrateFileEntry{
				RelativePath:  fe.RelativePath,
				Source:        fe.SourceID,
				SHA256:        fe.SHA256,
				Bytes:         fe.Bytes,
				SourceModTime: fe.SourceModTime,
				Action:        fe.Action,
			})
		}
		manifestConflicts := make([]memoryMigrateConflict, 0, len(conflicts))
		for _, c := range conflicts {
			manifestConflicts = append(manifestConflicts, memoryMigrateConflict{
				RelativePath:  c.RelativePath,
				Kind:          c.Kind,
				FirstSource:   c.FirstSource,
				FirstSHA256:   c.FirstSHA256,
				FirstBytes:    c.FirstBytes,
				FirstModTime:  c.FirstModTime,
				SecondSource:  c.SecondSource,
				SecondSHA256:  c.SecondSHA256,
				SecondBytes:   c.SecondBytes,
				SecondModTime: c.SecondModTime,
			})
		}
		manifest := memoryMigrateManifest{
			SchemaVersion:  memoryMigrateSchema,
			MigratedAt:     now.UTC(),
			Sources:        dataSources,
			Destination:    proj.Slug,
			ConflictPolicy: *conflictPolicy,
			Entries:        manifestEntries,
			Conflicts:      manifestConflicts,
		}
		manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
		if err != nil {
			e.errf("cortex link: encode manifest: %s", formatCortexErr(err, *private, "manifest encoding failed"))
			return exitFailed
		}
		if _, err := verifyMigrateRootDir(memDir); err != nil {
			e.errf("cortex link: %s", formatCortexErr(err, *private, "canonical memory directory verification failed"))
			return exitFailed
		}
		if err := snapshot.WriteFileAtomic(manifestPath, append(manifestBytes, '\n'), 0o600, true); err != nil {
			e.errf("cortex link: write manifest: %s", formatCortexErr(err, *private, "manifest write failed"))
			return exitFailed
		}
		if *private {
			rep.ManifestPath = manifestPath
		}
	}

	// 2 & 3. Link unlinked_data (rename to backup first) and unlinked_empty targets.
	anyFailed := false
	anySucceeded := rep.Initialized || len(toWrite) > 0
	for i, t := range targets {
		switch rep.Targets[i].Action {
		case "backup_and_link":
			info, lerr := os.Lstat(t.Path)
			if lerr != nil || info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
				rep.Targets[i].Action = "failed"
				rep.Targets[i].Reason = "target changed before backup"
				anyFailed = true
				continue
			}
			backupPath, backupName, berr := chooseCortexBackupPath(t.ProjectDir, now)
			if berr != nil {
				rep.Targets[i].Action = "failed"
				rep.Targets[i].Reason = formatCortexErr(berr, *private, "backup path selection failed")
				anyFailed = true
				continue
			}
			if rerr := os.Rename(t.Path, backupPath); rerr != nil {
				rep.Targets[i].Action = "failed"
				if *private {
					rep.Targets[i].Reason = fmt.Sprintf("backup rename failed: %v", rerr)
				} else {
					rep.Targets[i].Reason = "backup rename failed"
				}
				anyFailed = true
				continue
			}
			if serr := cortexCreateSymlink(memDir, t.Path); serr != nil {
				_ = os.Rename(backupPath, t.Path)
				rep.Targets[i].Action = "failed"
				if *private {
					rep.Targets[i].Reason = fmt.Sprintf("symlink creation failed: %v", serr)
				} else {
					rep.Targets[i].Reason = "symlink creation failed"
				}
				anyFailed = true
				continue
			}
			anySucceeded = true
			rep.Targets[i].BackupName = backupName
			if *private {
				rep.Targets[i].BackupPath = backupPath
				rep.Targets[i].SymlinkTarget = memDir
			}

		case "link":
			if perr := ensureParentDirsNoFollow(t.ConfigRoot, t.ProjectDir); perr != nil {
				rep.Targets[i].Action = "failed"
				rep.Targets[i].Reason = formatCortexErr(perr, *private, "parent directory setup failed")
				anyFailed = true
				continue
			}
			if info, lerr := os.Lstat(t.Path); lerr == nil {
				if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
					rep.Targets[i].Action = "failed"
					rep.Targets[i].Reason = "target path appeared before linking"
					anyFailed = true
					continue
				}
				entries, rerr := readDirNoFollow(t.Path)
				if rerr != nil || len(entries) != 0 {
					rep.Targets[i].Action = "failed"
					rep.Targets[i].Reason = "target directory is no longer empty; re-run cortex link"
					anyFailed = true
					continue
				}
				if rmErr := os.Remove(t.Path); rmErr != nil {
					rep.Targets[i].Action = "failed"
					if *private {
						rep.Targets[i].Reason = fmt.Sprintf("remove empty directory failed: %v", rmErr)
					} else {
						rep.Targets[i].Reason = "remove empty directory failed"
					}
					anyFailed = true
					continue
				}
			} else if !errors.Is(lerr, fs.ErrNotExist) {
				rep.Targets[i].Action = "failed"
				rep.Targets[i].Reason = formatCortexErr(lerr, *private, "target path could not be examined")
				anyFailed = true
				continue
			}
			if serr := cortexCreateSymlink(memDir, t.Path); serr != nil {
				rep.Targets[i].Action = "failed"
				if *private {
					rep.Targets[i].Reason = fmt.Sprintf("symlink creation failed: %v", serr)
				} else {
					rep.Targets[i].Reason = "symlink creation failed"
				}
				anyFailed = true
				continue
			}
			anySucceeded = true
			if *private {
				rep.Targets[i].SymlinkTarget = memDir
			}
		}
	}

	// 4. Optionally bind unbound registered loops.
	if *bindLoops {
		for i, l := range matchedLoops {
			if rep.Loops[i].Action != "bind" {
				continue
			}
			outcome, berr := bindLoopMemoryDirToCortex(l.Config, memDir)
			rep.Loops[i].Action = outcome
			if berr != nil {
				rep.Loops[i].Reason = formatCortexErr(berr, *private, "loop memory-dir binding failed")
				anyFailed = true
			} else if outcome == "bound" {
				anySucceeded = true
			}
		}
	}

	if anyFailed {
		if anySucceeded {
			rep.Outcome = "partial"
		} else {
			rep.Outcome = "failed"
		}
	} else {
		rep.Outcome = "linked"
	}
	writeCortexLinkOutput(e, rep, *private, *asJSON)
	if anyFailed {
		return exitFailed
	}
	return exitOK
}

func writeCortexLinkOutput(e env, r cortexLinkReport, private, asJSON bool) {
	if asJSON {
		_ = json.NewEncoder(e.stdout).Encode(r)
		return
	}
	header := "Linked Cortex memory"
	if r.DryRun {
		header = "Dry run (no changes made)"
	} else if r.Outcome == "conflicts" {
		header = "Refused due to conflicts (no changes made)"
	} else if r.Outcome == "partial" {
		header = "Partially linked Cortex memory (some operations failed)"
	} else if r.Outcome == "failed" {
		header = "Failed to link Cortex memory"
	}
	fmt.Fprintf(e.stdout, "%s for project %s\n", header, r.Slug)
	if private && r.MemoryDir != "" {
		fmt.Fprintf(e.stdout, "  memory: %s\n", control.MemoryDirPathText(r.MemoryDir))
	}
	if len(r.Files) > 0 || len(r.Conflicts) > 0 {
		fmt.Fprintf(e.stdout, "  files considered: %d; conflicts: %d\n", len(r.Files), len(r.Conflicts))
		for _, fe := range r.Files {
			fmt.Fprintf(e.stdout, "    [%s] %s (%d bytes, sha256=%s, source=%s)\n", fe.Action, fe.RelativePath, fe.Bytes, fe.SHA256[:12], fe.SourceID)
		}
		for _, c := range r.Conflicts {
			fmt.Fprintf(e.stdout, "    CONFLICT (%s) %s: %s (sha256=%s, %d bytes, %s) vs %s (sha256=%s, %d bytes, %s)\n",
				c.Kind, c.RelativePath,
				c.FirstSource, c.FirstSHA256[:12], c.FirstBytes, c.FirstModTime.Format(time.RFC3339),
				c.SecondSource, c.SecondSHA256[:12], c.SecondBytes, c.SecondModTime.Format(time.RFC3339))
		}
	}
	fmt.Fprintf(e.stdout, "  provider targets (%d):\n", len(r.Targets))
	for _, t := range r.Targets {
		fmt.Fprintf(e.stdout, "    - %s [%s]: %s -> %s", t.ID, t.Label, t.PriorState, t.Action)
		if t.BackupName != "" {
			fmt.Fprintf(e.stdout, " (backup: %s)", t.BackupName)
		}
		if t.Reason != "" {
			fmt.Fprintf(e.stdout, " (%s)", t.Reason)
		}
		fmt.Fprintln(e.stdout)
		if private && t.Path != "" {
			fmt.Fprintf(e.stdout, "      path: %s\n", control.MemoryDirPathText(t.Path))
		}
		if private && t.BackupPath != "" {
			fmt.Fprintf(e.stdout, "      backup: %s\n", control.MemoryDirPathText(t.BackupPath))
		}
	}
	if r.BindLoops {
		fmt.Fprintf(e.stdout, "  registered loops (%d):\n", len(r.Loops))
		for _, l := range r.Loops {
			fmt.Fprintf(e.stdout, "    - %s (%s): %s -> %s", l.Loop, l.ID, l.PriorState, l.Action)
			if l.Reason != "" {
				fmt.Fprintf(e.stdout, " (%s)", l.Reason)
			}
			fmt.Fprintln(e.stdout)
		}
	}
	if private && r.ManifestPath != "" {
		fmt.Fprintf(e.stdout, "  manifest: %s\n", control.MemoryDirPathText(r.ManifestPath))
	}
}

// --- cortex unlink ---

func cortexUnlinkCommand(e env, args []string) int {
	fl := flag.NewFlagSet("cortex unlink", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	project := fl.String("project", "", "project directory (defaults to working directory)")
	slug := fl.String("slug", "", "explicit project slug ([a-z0-9][a-z0-9-]{0,47})")
	dryRun := fl.Bool("dry-run", false, "preview targets to unlink without writing anything")
	private := fl.Bool("private", false, "include private filesystem paths in output")
	asJSON := fl.Bool("json", false, "machine-readable JSON report")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fl.SetOutput(e.stdout)
			fl.PrintDefaults()
			return exitOK
		}
		e.errf("usage: looptender cortex unlink [--project DIR] [--slug NAME] [--dry-run] [--private] [--json]")
		return exitUsage
	}
	if fl.NArg() != 0 {
		e.errf("usage: looptender cortex unlink [--project DIR] [--slug NAME] [--dry-run] [--private] [--json]")
		return exitUsage
	}
	if !cortexSymlinksSupported() {
		e.errf("cortex unlink: symbolic link unlinking is unsupported on this platform")
		return exitFailed
	}

	visited := map[string]bool{}
	fl.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	proj, err := resolveCortexProject(*project, visited["project"], *slug, visited["slug"])
	if err != nil {
		e.errf("cortex unlink: %s", formatCortexErr(err, *private, "project could not be resolved"))
		return exitUsage
	}

	targets := discoverCortexTargets(proj.RepoPath, proj.MemoryDir)
	linkedCount := 0
	for _, t := range targets {
		if t.State == cortexTargetLinked {
			linkedCount++
		}
	}

	var scanned []scannedMigrateFile
	if linkedCount > 0 {
		canonObs := observeMemoryDir(proj.MemoryDir, memoryDirForbiddenRootsFor("", ""))
		if canonObs.State != control.MemoryDirPresent {
			e.errf("cortex unlink: canonical memory directory is %s; cannot safely copy files to detach symlinks", canonObs.State)
			return exitFailed
		}
		fileCount := 0
		var totalBytes int64
		items, serr := scanMigrateTree(proj.MemoryDir, &fileCount, &totalBytes, defaultMigrateBounds)
		if serr != nil {
			e.errf("cortex unlink: scan canonical memory directory: %s", formatCortexErr(serr, *private, "canonical memory directory scan failed"))
			return exitFailed
		}
		scanned = items
	}

	actions := make([]cortexUnlinkTargetAction, 0, len(targets))
	for _, t := range targets {
		a := cortexUnlinkTargetAction{
			ID:         t.ID,
			Kind:       t.Kind,
			Label:      t.Label,
			AccountID:  t.AccountID,
			PriorState: t.State,
		}
		if *private {
			a.Path = t.Path
		}
		if t.State == cortexTargetLinked {
			a.Action = "unlink"
			a.Files = len(scanned)
		} else {
			a.Action = "skip"
			a.Reason = "target is not linked to this project's canonical memory directory"
		}
		actions = append(actions, a)
	}

	rep := cortexUnlinkReport{
		SchemaVersion: cortexSchemaVersion,
		Operation:     "unlink",
		DryRun:        *dryRun,
		Outcome:       "preview",
		Slug:          proj.Slug,
		FileCount:     len(scanned),
		Targets:       actions,
	}
	if *private {
		rep.RepoPath = proj.RepoPath
		rep.MemoryDir = proj.MemoryDir
	}

	if linkedCount == 0 {
		if !*dryRun {
			rep.Outcome = "nothing_to_do"
		}
		writeCortexUnlinkOutput(e, rep, *private, *asJSON)
		return exitOK
	}

	if *dryRun {
		writeCortexUnlinkOutput(e, rep, *private, *asJSON)
		return exitOK
	}

	anyFailed := false
	unlinkedCount := 0
	for i, t := range targets {
		if rep.Targets[i].Action != "unlink" {
			continue
		}
		if uerr := replaceSymlinkWithPrivateCopy(t.Path, t.ProjectDir, proj.MemoryDir, scanned); uerr != nil {
			rep.Targets[i].Action = "failed"
			rep.Targets[i].Reason = formatCortexErr(uerr, *private, "unlink private copy failed")
			anyFailed = true
			continue
		}
		rep.Targets[i].Action = "unlinked"
		unlinkedCount++
	}

	if anyFailed {
		if unlinkedCount > 0 {
			rep.Outcome = "partial"
		} else {
			rep.Outcome = "failed"
		}
	} else {
		rep.Outcome = "unlinked"
	}
	writeCortexUnlinkOutput(e, rep, *private, *asJSON)
	if anyFailed {
		return exitFailed
	}
	return exitOK
}

func replaceSymlinkWithPrivateCopy(linkPath, parentDir, canonicalDir string, files []scannedMigrateFile) error {
	info, err := os.Lstat(linkPath)
	if err != nil {
		return fmt.Errorf("cannot inspect link: %w", err)
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		return safeErr("target is no longer a symbolic link")
	}
	rawLink, err := os.Readlink(linkPath)
	if err != nil || !symlinkPointsTo(linkPath, rawLink, canonicalDir) {
		return safeErr("symbolic link target changed before unlink")
	}
	stagingDir, err := os.MkdirTemp(parentDir, ".memory-unlink-*")
	if err != nil {
		return fmt.Errorf("create staging directory: %w", err)
	}
	cleanupStaging := true
	defer func() {
		if cleanupStaging {
			_ = os.RemoveAll(stagingDir)
		}
	}()
	if err := cortexChmodDirNoFollow(stagingDir, 0o700); err != nil {
		return err
	}
	if _, err := verifyMigrateRootDir(stagingDir); err != nil {
		return err
	}
	for _, item := range files {
		if err := ensureNoSymlinkParentDir(stagingDir, item.rel); err != nil {
			return err
		}
		dstPath := filepath.Join(stagingDir, filepath.FromSlash(item.rel))
		if err := copyMigratedFile(item, dstPath, defaultMigrateBounds.FileBytes); err != nil {
			return fmt.Errorf("copy %s: %w", item.rel, err)
		}
	}
	if err := os.Remove(linkPath); err != nil {
		return fmt.Errorf("remove symbolic link: %w", err)
	}
	if err := os.Rename(stagingDir, linkPath); err != nil {
		_ = cortexCreateSymlink(canonicalDir, linkPath)
		return fmt.Errorf("install private copy: %w", err)
	}
	cleanupStaging = false
	return nil
}

func writeCortexUnlinkOutput(e env, r cortexUnlinkReport, private, asJSON bool) {
	if asJSON {
		_ = json.NewEncoder(e.stdout).Encode(r)
		return
	}
	header := "Unlinked Cortex memory"
	if r.DryRun {
		header = "Dry run (no changes made)"
	} else if r.Outcome == "nothing_to_do" {
		header = "No linked targets to unlink"
	} else if r.Outcome == "partial" {
		header = "Partially unlinked Cortex memory (some operations failed)"
	} else if r.Outcome == "failed" {
		header = "Failed to unlink Cortex memory"
	}
	fmt.Fprintf(e.stdout, "%s for project %s\n", header, r.Slug)
	if private && r.MemoryDir != "" {
		fmt.Fprintf(e.stdout, "  memory: %s\n", control.MemoryDirPathText(r.MemoryDir))
	}
	for _, t := range r.Targets {
		fmt.Fprintf(e.stdout, "  - %s [%s]: %s -> %s", t.ID, t.Label, t.PriorState, t.Action)
		if t.Files > 0 {
			fmt.Fprintf(e.stdout, " (%d files)", t.Files)
		}
		if t.Reason != "" {
			fmt.Fprintf(e.stdout, " (%s)", t.Reason)
		}
		fmt.Fprintln(e.stdout)
		if private && t.Path != "" {
			fmt.Fprintf(e.stdout, "    path: %s\n", control.MemoryDirPathText(t.Path))
		}
	}
}

// --- cortex manifest ---

func cortexManifestCommand(e env, args []string, nowFn func() time.Time) int {
	fl := flag.NewFlagSet("cortex manifest", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	project := fl.String("project", "", "project directory (defaults to working directory)")
	slug := fl.String("slug", "", "explicit project slug ([a-z0-9][a-z0-9-]{0,47})")
	private := fl.Bool("private", false, "include private filesystem paths in output")
	asJSON := fl.Bool("json", false, "machine-readable JSON report")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fl.SetOutput(e.stdout)
			fl.PrintDefaults()
			return exitOK
		}
		e.errf("usage: looptender cortex manifest [--project DIR] [--slug NAME] [--private] [--json]")
		return exitUsage
	}
	if fl.NArg() != 0 {
		e.errf("usage: looptender cortex manifest [--project DIR] [--slug NAME] [--private] [--json]")
		return exitUsage
	}
	visited := map[string]bool{}
	fl.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	proj, err := resolveCortexProject(*project, visited["project"], *slug, visited["slug"])
	if err != nil {
		e.errf("cortex manifest: %s", formatCortexErr(err, *private, "project could not be resolved"))
		return exitUsage
	}

	canonObs := observeMemoryDir(proj.MemoryDir, memoryDirForbiddenRootsFor("", ""))
	if canonObs.State != control.MemoryDirPresent {
		if canonObs.Reason != "" {
			e.errf("cortex manifest: canonical memory directory is %s: %s", canonObs.State, canonObs.Reason)
		} else {
			e.errf("cortex manifest: canonical memory directory is %s; initialize it with looptender cortex init", canonObs.State)
		}
		return exitFailed
	}

	fileCount := 0
	var totalBytes int64
	scanned, serr := scanMigrateTree(proj.MemoryDir, &fileCount, &totalBytes, defaultMigrateBounds)
	if serr != nil {
		e.errf("cortex manifest: scan canonical memory directory: %s", formatCortexErr(serr, *private, "canonical memory directory scan failed"))
		return exitFailed
	}

	entries := make([]cortexsync.Entry, 0, len(scanned))
	for _, it := range scanned {
		if it.rel == memoryMigrateManifestFile || strings.HasSuffix(it.rel, "/"+memoryMigrateManifestFile) {
			continue
		}
		entries = append(entries, cortexsync.Entry{
			RelativePath: it.rel,
			SHA256:       it.sha256,
			Bytes:        it.bytes,
			ModTime:      it.modTime,
		})
	}

	manifest, merr := cortexsync.BuildManifest(proj.Slug, nowFn(), entries)
	if merr != nil {
		e.errf("cortex manifest: %s", formatCortexErr(merr, *private, "manifest build failed"))
		return exitFailed
	}

	rep := cortexManifestReport{
		SchemaVersion: cortexSchemaVersion,
		Operation:     "manifest",
		Slug:          proj.Slug,
		Manifest:      manifest,
	}
	if *private {
		rep.RepoPath = proj.RepoPath
		rep.MemoryDir = proj.MemoryDir
	}

	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(rep) != nil {
			return exitFailed
		}
		return exitOK
	}

	shortHash := manifest.TreeSHA256
	if len(shortHash) > 12 {
		shortHash = shortHash[:12]
	}
	fmt.Fprintf(e.stdout, "Cortex sync manifest for project %s\n", rep.Slug)
	fmt.Fprintf(e.stdout, "  files: %d (%d bytes)\n", manifest.EntryCount, manifest.TotalBytes)
	fmt.Fprintf(e.stdout, "  treeSha256: %s\n", shortHash)
	if *private {
		fmt.Fprintf(e.stdout, "  project: %s\n", control.MemoryDirPathText(rep.RepoPath))
		fmt.Fprintf(e.stdout, "  memory: %s\n", control.MemoryDirPathText(rep.MemoryDir))
	}
	return exitOK
}

// --- Read-only panel projection (stat-only, zero paths) ---

// dockCortexOf computes a stat-only Cortex status summary for the local panel's
// loop detail view. It never opens or reads files inside any memory directory,
// never exposes filesystem paths, and returns nil when the loop has neither a
// memory-dir binding nor a matching registered Cortex project.
func dockCortexOf(cfg *config.Config, accountsDir string) *dockCortexView {
	if cfg == nil {
		return nil
	}
	matched, projectsBase, _, lookupErr := lookupCortexForRepos(cfg.Loop.Progress.Repositories)
	if lookupErr != nil {
		matched = nil
	}
	canonicalDir := ""
	if matched != nil && projectsBase != "" {
		canonicalDir = filepath.Join(projectsBase, matched.Slug, "memory")
	}

	memView, matchesCortex := loopMemoryDirMatchesCortex(cfg, canonicalDir)
	if memView == nil {
		if matched == nil {
			return nil
		}
		linkedCount, driftedCount, targetCount := countDockCortexTargets(matched.RepoPath, canonicalDir, accountsDir)
		return &dockCortexView{
			Slug:         matched.Slug,
			State:        "unlinked",
			LinkedCount:  linkedCount,
			DriftedCount: driftedCount,
			TargetCount:  targetCount,
		}
	}

	if memView.State != control.MemoryDirPresent {
		slug := ""
		if matched != nil {
			slug = matched.Slug
		}
		return &dockCortexView{
			Slug:  slug,
			State: memView.State,
		}
	}

	if matchesCortex && matched != nil {
		linkedCount, driftedCount, targetCount := countDockCortexTargets(matched.RepoPath, canonicalDir, accountsDir)
		state := "bound"
		if driftedCount > 0 {
			state = "drifted"
		} else if linkedCount > 0 {
			state = "linked"
		}
		return &dockCortexView{
			Slug:         matched.Slug,
			State:        state,
			LinkedCount:  linkedCount,
			DriftedCount: driftedCount,
			TargetCount:  targetCount,
			ChangedAt:    memView.ChangedAt,
		}
	}

	return &dockCortexView{
		State:     "bound",
		ChangedAt: memView.ChangedAt,
	}
}

func countDockCortexTargets(repoPath, canonicalDir, accountsDir string) (linkedCount, driftedCount, targetCount int) {
	for _, t := range discoverCortexTargetsWithAccountsDir(repoPath, canonicalDir, accountsDir) {
		switch t.State {
		case cortexTargetLinked:
			linkedCount++
			targetCount++
		case cortexTargetUnlinkedData, cortexTargetDivergedSymlink:
			driftedCount++
			targetCount++
		case cortexTargetUnsupported:
			targetCount++
		case cortexTargetUnlinkedEmpty:
			if t.ConfigRootExists {
				targetCount++
			}
		}
	}
	return linkedCount, driftedCount, targetCount
}
