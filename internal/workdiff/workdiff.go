package workdiff

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/gitexec"
	"github.com/looptender/looptender/internal/winbatch"
)

const (
	DefaultMaxDiffBytes   = 256 << 10
	DefaultMaxDiffLines   = 2000
	DefaultMaxFiles       = 200
	DefaultCommandTimeout = 5 * time.Second
	DefaultTotalTimeout   = 10 * time.Second
	maxMetaBytes          = 512 << 10
)

var (
	ErrContainment = errors.New("worktree path is outside allowed root or traverses a symlink")
	ErrUnavailable = errors.New("worktree is unavailable")
)

var (
	safeRefPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`)
	commitPattern  = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
)

type Options struct {
	AllowedRoot    string
	BaseRef        string
	MaxDiffBytes   int
	MaxDiffLines   int
	MaxFiles       int
	CommandTimeout time.Duration
	TotalTimeout   time.Duration
	GitBin         string
}

type FileStat struct {
	Path      string `json:"path"`
	Status    string `json:"status"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Binary    bool   `json:"binary,omitempty"`
}

type Result struct {
	Branch         string     `json:"branch"`
	Detached       bool       `json:"detached,omitempty"`
	Base           string     `json:"base"`
	BaseResolved   bool       `json:"baseResolved"`
	Ahead          int        `json:"ahead"`
	Behind         int        `json:"behind"`
	Dirty          bool       `json:"dirty"`
	StagedFiles    int        `json:"stagedFiles"`
	UnstagedFiles  int        `json:"unstagedFiles"`
	UntrackedFiles int        `json:"untrackedFiles"`
	Files          []FileStat `json:"files"`
	OmittedFiles   int        `json:"omittedFiles,omitempty"`
	FilesTruncated bool       `json:"filesTruncated,omitempty"`
	Diff           string     `json:"diff"`
	DiffBytes      int        `json:"diffBytes"`
	DiffLines      int        `json:"diffLines"`
	Truncated      bool       `json:"truncated"`
}

func (o Options) normalized() Options {
	if o.MaxDiffBytes <= 0 {
		o.MaxDiffBytes = DefaultMaxDiffBytes
	}
	if o.MaxDiffLines <= 0 {
		o.MaxDiffLines = DefaultMaxDiffLines
	}
	if o.MaxFiles <= 0 {
		o.MaxFiles = DefaultMaxFiles
	}
	if o.CommandTimeout <= 0 {
		o.CommandTimeout = DefaultCommandTimeout
	}
	if o.TotalTimeout <= 0 {
		o.TotalTimeout = DefaultTotalTimeout
	}
	if o.GitBin == "" {
		o.GitBin = "git"
	}
	return o
}

func pathWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

func validateWorktreePath(worktree, allowedRoot string) (string, error) {
	if worktree == "" || allowedRoot == "" || !filepath.IsAbs(worktree) || !filepath.IsAbs(allowedRoot) {
		return "", ErrContainment
	}
	cleanRoot := filepath.Clean(allowedRoot)
	cleanWT := filepath.Clean(worktree)
	rootInfo, err := os.Lstat(cleanRoot)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", ErrUnavailable
		}
		return "", ErrUnavailable
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 {
		return "", ErrContainment
	}
	if !rootInfo.Mode().IsDir() {
		return "", ErrUnavailable
	}
	resolvedRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return "", ErrUnavailable
	}
	base := cleanRoot
	if !pathWithin(cleanRoot, cleanWT) {
		if pathWithin(resolvedRoot, cleanWT) {
			base = resolvedRoot
		} else {
			return "", ErrContainment
		}
	}
	rel, err := filepath.Rel(base, cleanWT)
	if err != nil {
		return "", ErrContainment
	}
	if rel != "." {
		cur := base
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			if part == "" || part == "." {
				continue
			}
			cur = filepath.Join(cur, part)
			fi, lerr := os.Lstat(cur)
			if lerr != nil {
				if errors.Is(lerr, fs.ErrNotExist) {
					return "", ErrUnavailable
				}
				return "", ErrUnavailable
			}
			if fi.Mode()&os.ModeSymlink != 0 {
				return "", ErrContainment
			}
			if !fi.Mode().IsDir() {
				return "", ErrUnavailable
			}
		}
	}
	resolvedWT, err := filepath.EvalSymlinks(cleanWT)
	if err != nil {
		return "", ErrUnavailable
	}
	if !pathWithin(resolvedRoot, resolvedWT) {
		return "", ErrContainment
	}
	return resolvedWT, nil
}

func sanitizedGitEnv() []string {
	stripped := map[string]bool{
		"GIT_DIR":                          true,
		"GIT_WORK_TREE":                    true,
		"GIT_INDEX_FILE":                   true,
		"GIT_COMMON_DIR":                   true,
		"GIT_OBJECT_DIRECTORY":             true,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
		"GIT_CONFIG_PARAMETERS":            true,
		"GIT_CONFIG_COUNT":                 true,
		"GIT_EXTERNAL_DIFF":                true,
		"GIT_OPTIONAL_LOCKS":               true,
		"GIT_TERMINAL_PROMPT":              true,
		"LC_ALL":                           true,
	}
	src := os.Environ()
	out := make([]string, 0, len(src)+3)
	for _, kv := range src {
		k, _, ok := strings.Cut(kv, "=")
		if ok && stripped[k] {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	return out
}

type cappedCancelWriter struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
	cancel    context.CancelFunc
}

func (w *cappedCancelWriter) Write(p []byte) (int, error) {
	if w.truncated {
		return len(p), nil
	}
	rem := w.limit - w.buf.Len()
	if len(p) > rem {
		if rem > 0 {
			_, _ = w.buf.Write(p[:rem])
		}
		w.truncated = true
		w.cancel()
		return len(p), nil
	}
	_, _ = w.buf.Write(p)
	return len(p), nil
}

func runGitBounded(ctx context.Context, gitBin, dir string, timeout time.Duration, maxBytes int, args ...string) ([]byte, bool, error) {
	return runGitWith(ctx, gitexec.ProgressEnv, gitBin, dir, timeout, maxBytes, args...)
}

func runGitWith(ctx context.Context, env func(base []string) []string, gitBin, dir string, timeout time.Duration, maxBytes int, args ...string) ([]byte, bool, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	fullArgs := append([]string{"--no-optional-locks", "-c", "core.quotepath=false", "-C", dir}, args...)
	cmd := exec.CommandContext(cctx, gitBin, gitexec.IsolatedArgs(fullArgs...)...)
	cmd.Env = env(sanitizedGitEnv())
	cmd.WaitDelay = 200 * time.Millisecond
	out := &cappedCancelWriter{limit: maxBytes, cancel: cancel}
	var stderr bytes.Buffer
	cmd.Stdout = out
	cmd.Stderr = &limitedBuffer{buf: &stderr, limit: 4096}
	winbatch.Quote(cmd)
	runErr := cmd.Run()
	if out.truncated {
		return out.buf.Bytes(), true, nil
	}
	if runErr != nil {
		return out.buf.Bytes(), false, runErr
	}
	return out.buf.Bytes(), false, nil
}

type limitedBuffer struct {
	buf   *bytes.Buffer
	limit int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	rem := l.limit - l.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			_, _ = l.buf.Write(p[:rem])
		} else {
			_, _ = l.buf.Write(p)
		}
	}
	return len(p), nil
}

func validRef(ref string) bool {
	return ref != "" && safeRefPattern.MatchString(ref) && !strings.Contains(ref, "..")
}

func Read(ctx context.Context, worktree string, opts Options) (Result, error) {
	opts = opts.normalized()
	resolvedWT, err := validateWorktreePath(worktree, opts.AllowedRoot)
	if err != nil {
		return Result{}, err
	}
	tctx, cancel := context.WithTimeout(ctx, opts.TotalTimeout)
	defer cancel()

	topBytes, _, err := runGitBounded(tctx, opts.GitBin, resolvedWT, opts.CommandTimeout, 4096, "rev-parse", "--show-toplevel")
	if err != nil {
		return Result{}, ErrUnavailable
	}
	topPath := strings.TrimSpace(string(topBytes))
	if topPath == "" {
		return Result{}, ErrUnavailable
	}
	resolvedTop, err := filepath.EvalSymlinks(topPath)
	if err != nil || resolvedTop != resolvedWT {
		return Result{}, ErrContainment
	}

	res := Result{
		Base:  opts.BaseRef,
		Files: []FileStat{},
	}

	if brBytes, _, berr := runGitBounded(tctx, opts.GitBin, resolvedWT, opts.CommandTimeout, 4096, "symbolic-ref", "--quiet", "--short", "HEAD"); berr == nil {
		res.Branch = strings.TrimSpace(string(brBytes))
	} else if headBytes, _, herr := runGitBounded(tctx, opts.GitBin, resolvedWT, opts.CommandTimeout, 4096, "rev-parse", "--short", "HEAD"); herr == nil {
		res.Branch = strings.TrimSpace(string(headBytes))
		res.Detached = true
	}

	diffTarget := "HEAD"
	if validRef(opts.BaseRef) {
		if baseOut, _, berr := runGitBounded(tctx, opts.GitBin, resolvedWT, opts.CommandTimeout, 4096, "rev-parse", "--verify", "--quiet", opts.BaseRef+"^{commit}"); berr == nil && commitPattern.MatchString(strings.TrimSpace(string(baseOut))) {
			res.BaseResolved = true
			if lrBytes, _, lerr := runGitBounded(tctx, opts.GitBin, resolvedWT, opts.CommandTimeout, 4096, "rev-list", "--left-right", "--count", opts.BaseRef+"...HEAD"); lerr == nil {
				behind, ahead, ok := parseLeftRightCounts(string(lrBytes))
				if ok {
					res.Behind = behind
					res.Ahead = ahead
				}
			}
			if mbBytes, _, merr := runGitBounded(tctx, opts.GitBin, resolvedWT, opts.CommandTimeout, 4096, "merge-base", opts.BaseRef, "HEAD"); merr == nil {
				if mb := strings.TrimSpace(string(mbBytes)); commitPattern.MatchString(mb) {
					diffTarget = mb
				}
			}
		}
	}

	view, err := gitexec.OpenView(tctx, resolvedWT, func(v *gitexec.View, args ...string) (string, error) {
		if v != nil {
			out, _, err := runGitWith(tctx, v.Env, opts.GitBin, resolvedWT, opts.CommandTimeout, maxMetaBytes, args...)
			return string(out), err
		}
		out, truncated, err := runGitBounded(tctx, opts.GitBin, resolvedWT, opts.CommandTimeout, maxMetaBytes, args...)
		if err == nil && truncated {
			err = ErrUnavailable
		}
		return string(out), err
	})
	if err != nil {
		return Result{}, ErrUnavailable
	}
	defer view.Close()
	inTree := func(limit int, command string, args ...string) ([]byte, bool, error) {
		return runGitWith(tctx, view.Env, opts.GitBin, resolvedWT, opts.CommandTimeout, limit, append([]string{command, "--ignore-submodules=dirty", "--no-renames"}, args...)...)
	}
	diff := func(limit int, args ...string) ([]byte, bool, error) {
		return inTree(limit, "diff", append([]string{"--submodule=short", "--no-ext-diff", "--no-textconv", "--no-color"}, args...)...)
	}

	var untracked []string
	var metaTruncated bool
	if stBytes, stTrunc, serr := inTree(maxMetaBytes, "status", "--porcelain=v1", "--untracked-files=normal"); serr == nil || stTrunc {
		res.StagedFiles, res.UnstagedFiles, res.UntrackedFiles, untracked = parsePorcelainStatus(string(stBytes))
		res.Dirty = res.StagedFiles > 0 || res.UnstagedFiles > 0 || res.UntrackedFiles > 0
		if stTrunc {
			metaTruncated = true
		}
	}

	numstatBytes, numTrunc, _ := diff(maxMetaBytes, "--numstat", diffTarget)
	nameStatusBytes, nsTrunc, _ := diff(maxMetaBytes, "--name-status", diffTarget)
	files := mergeFileStats(string(numstatBytes), string(nameStatusBytes), untracked)
	if len(files) > opts.MaxFiles {
		res.OmittedFiles = len(files) - opts.MaxFiles
		res.FilesTruncated = true
		files = files[:opts.MaxFiles]
	}
	if metaTruncated || numTrunc || nsTrunc {
		res.FilesTruncated = true
	}
	res.Files = files

	diffBytes, diffByteTrunc, derr := diff(opts.MaxDiffBytes, "--patch", "--unified=3", diffTarget)
	if derr != nil && !diffByteTrunc {
		return Result{}, ErrUnavailable
	}
	diffText, diffLines, trunc := capDiffOutput(diffBytes, diffByteTrunc, opts.MaxDiffLines)
	res.Diff = diffText
	res.DiffBytes = len(diffText)
	res.DiffLines = diffLines
	res.Truncated = trunc

	return res, nil
}

func parseLeftRightCounts(raw string) (behind, ahead int, ok bool) {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) != 2 {
		return 0, 0, false
	}
	b, err1 := strconv.Atoi(fields[0])
	a, err2 := strconv.Atoi(fields[1])
	if err1 != nil || err2 != nil || b < 0 || a < 0 {
		return 0, 0, false
	}
	return b, a, true
}

func parsePorcelainStatus(raw string) (staged, unstaged, untrackedCount int, untracked []string) {
	for _, line := range strings.Split(raw, "\n") {
		if len(line) < 3 {
			continue
		}
		x, y := line[0], line[1]
		if x == '?' && y == '?' {
			untrackedCount++
			p := filePath(line[3:])
			if p != "" {
				untracked = append(untracked, p)
			}
			continue
		}
		if x != ' ' && x != '!' {
			staged++
		}
		if y != ' ' && y != '!' {
			unstaged++
		}
	}
	return staged, unstaged, untrackedCount, untracked
}

func filePath(p string) string {
	name := p
	if strings.HasPrefix(p, `"`) {
		unquoted, err := strconv.Unquote(p)
		if err != nil {
			return p
		}
		name = unquoted
	}
	if strings.ContainsFunc(name, hiddenInName) {
		return strconv.Quote(name)
	}
	return name
}

func hiddenInName(r rune) bool {
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)
}

func mapGitStatus(code string) string {
	if code == "" {
		return "modified"
	}
	switch code[0] {
	case 'A':
		return "added"
	case 'D':
		return "deleted"
	case 'M':
		return "modified"
	case 'T':
		return "typechange"
	case 'R':
		return "renamed"
	case 'C':
		return "copied"
	case 'U':
		return "unmerged"
	default:
		return "modified"
	}
}

func mergeFileStats(numstatRaw, nameStatusRaw string, untracked []string) []FileStat {
	byPath := map[string]*FileStat{}
	order := []string{}
	ensure := func(p string) *FileStat {
		if existing, ok := byPath[p]; ok {
			return existing
		}
		fs := &FileStat{Path: p, Status: "modified"}
		byPath[p] = fs
		order = append(order, p)
		return fs
	}
	for _, line := range strings.Split(nameStatusRaw, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 || parts[1] == "" {
			continue
		}
		entry := ensure(filePath(parts[1]))
		entry.Status = mapGitStatus(strings.TrimSpace(parts[0]))
	}
	for _, line := range strings.Split(numstatRaw, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 || parts[2] == "" {
			continue
		}
		entry := ensure(filePath(parts[2]))
		if parts[0] == "-" || parts[1] == "-" {
			entry.Binary = true
			continue
		}
		if a, err := strconv.Atoi(parts[0]); err == nil && a >= 0 {
			entry.Additions = a
		}
		if d, err := strconv.Atoi(parts[1]); err == nil && d >= 0 {
			entry.Deletions = d
		}
	}
	for _, p := range untracked {
		if _, exists := byPath[p]; !exists {
			byPath[p] = &FileStat{Path: p, Status: "untracked"}
			order = append(order, p)
		}
	}
	sort.Strings(order)
	out := make([]FileStat, 0, len(order))
	for _, p := range order {
		out = append(out, *byPath[p])
	}
	return out
}

func capDiffOutput(raw []byte, byteTruncated bool, maxLines int) (text string, lines int, truncated bool) {
	b := raw
	truncated = byteTruncated
	if byteTruncated && len(b) > 0 {
		start := len(b) - 1
		minStart := len(b) - (utf8.UTFMax - 1)
		if minStart < 0 {
			minStart = 0
		}
		for start > minStart && !utf8.RuneStart(b[start]) {
			start--
		}
		if utf8.RuneStart(b[start]) && !utf8.FullRune(b[start:]) {
			b = b[:start]
		}
	}
	s := strings.ToValidUTF8(string(b), "\ufffd")
	if s == "" {
		return "", 0, truncated
	}
	lineCount := 0
	var out strings.Builder
	for i := 0; i < len(s); {
		nl := strings.IndexByte(s[i:], '\n')
		var seg string
		if nl < 0 {
			seg = s[i:]
			i = len(s)
		} else {
			seg = s[i : i+nl+1]
			i += nl + 1
		}
		if lineCount >= maxLines {
			truncated = true
			break
		}
		out.WriteString(seg)
		lineCount++
	}
	return out.String(), lineCount, truncated
}
