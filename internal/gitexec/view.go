package gitexec

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/textfile"
	"github.com/looptender/looptender/internal/userdir"
	"github.com/looptender/looptender/internal/winbatch"
)

const (
	ViewsDirName     = "git-reads"
	viewPrefix       = "read-"
	keptPrefix       = "index-"
	viewLock         = "reading"
	viewStarting     = time.Minute
	viewAbandoned    = 24 * time.Hour
	maxSharedIndexes = 64
	maxIndexBytes    = 512 << 20
	maxPatternBytes  = 100 << 20
)

type View struct {
	folder  string
	tree    string
	objects string
	index   string
	exclude string
	attrs   string
	kept    string
	compare string
	copied  time.Time

	borrowed bool
	reading  *lock.Lock
}

type Reader func(v *View, args ...string) (string, error)

var (
	errViewPaths  = errors.New("git reported unexpected paths for this working tree")
	errViewFormat = errors.New("this repository's object format is not supported")
	errViewIndex  = errors.New("this repository's split index has too many parts to read")
)

var (
	viewCommit = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	viewWord   = regexp.MustCompile(`^[A-Za-z0-9]*$`)
)

var viewSettings = map[string]string{
	"core.filemode":          "fileMode",
	"core.symlinks":          "symlinks",
	"core.ignorecase":        "ignoreCase",
	"core.precomposeunicode": "precomposeUnicode",
	"core.trustctime":        "trustCtime",
	"core.checkstat":         "checkStat",
	"core.autocrlf":          "autocrlf",
	"core.eol":               "eol",
	"core.longpaths":         "longPaths",
	"core.fscache":           "fsCache",
	"core.sparsecheckout":    "sparseCheckout",
}

var viewPatternFiles = []struct{ key, setting, name string }{
	{"core.attributesfile", "attributesFile", "attributes"},
	{"core.excludesfile", "excludesFile", "ignore"},
}

func OpenView(ctx context.Context, dir string, read Reader) (*View, error) {
	out, err := read(nil, "rev-parse", "--git-path", "objects", "--git-path", "index", "--git-path", "info/exclude", "--git-path", "info/attributes", "--show-toplevel", "HEAD")
	if err != nil {
		return nil, err
	}
	v, commit, err := viewPaths(dir, out)
	if err != nil {
		return nil, err
	}
	listing, err := read(nil, "config", "--list", "-z")
	if err != nil {
		return nil, err
	}
	config, err := viewConfig(listing)
	if err != nil {
		return nil, err
	}
	patterns, err := v.patternFiles(listing, read)
	if err != nil {
		return nil, err
	}
	parent, err := userdir.State(ViewsDirName)
	if err != nil {
		return nil, err
	}
	if err := v.makeFolder(parent); err != nil {
		return nil, err
	}
	clearAbandonedViews(parent, time.Now())
	err = v.fill(ctx, commit, config, patterns)
	if err == nil {
		err = v.settleFiltered(filterNames(listing), read)
	}
	if err != nil {
		v.kept = ""
		v.Close()
		return nil, err
	}
	return v, nil
}

func (v *View) makeFolder(parent string) error {
	_, err := os.Lstat(filepath.Dir(parent))
	v.borrowed = errors.Is(err, os.ErrNotExist)
	for range 10 {
		if err = os.MkdirAll(parent, 0o700); err != nil {
			continue
		}
		if v.folder, err = os.MkdirTemp(parent, viewPrefix); err == nil {
			v.reading, _ = lock.AcquireNamed(v.folder, viewLock)
			return nil
		}
	}
	return err
}

func (v *View) Close() {
	if !v.borrowed {
		v.keepRefreshedIndex()
	}
	_ = v.reading.Release()
	_ = os.RemoveAll(v.folder)
	if v.borrowed {
		parent := filepath.Dir(v.folder)
		if os.Remove(parent) == nil {
			_ = os.Remove(filepath.Dir(parent))
		}
	}
}

func (v *View) keepRefreshedIndex() {
	index := filepath.Join(v.folder, "index")
	info, err := os.Lstat(index)
	if v.kept == "" || err != nil || info.ModTime().Equal(v.copied) {
		return
	}
	tree, _, _ := strings.Cut(strings.TrimPrefix(filepath.Base(v.kept), keptPrefix), "-")
	earlier, _ := filepath.Glob(filepath.Join(viewGlobEscape(filepath.Dir(v.kept)), keptPrefix+tree+"-*"))
	for _, path := range earlier {
		_ = os.Remove(path)
	}
	_ = os.Rename(index, v.kept)
}

func keptIndexName(index, config string, info os.FileInfo) string {
	short := func(text string) string {
		sum := sha256.Sum256([]byte(text))
		return hex.EncodeToString(sum[:12])
	}
	return keptPrefix + short(index) + "-" + short(fmt.Sprintf("%d\x00%d\x00%s", info.Size(), info.ModTime().UnixNano(), config))
}

func (v *View) Env(base []string) []string {
	env := append(IsolatedEnv(base), "GIT_DIR="+v.folder, "GIT_WORK_TREE="+v.tree, "GIT_OBJECT_DIRECTORY="+v.objects, "GIT_OPTIONAL_LOCKS=1")
	if v.compare != "" {
		env = append(env, "GIT_INDEX_FILE="+v.compare)
	}
	return env
}

func (v *View) Command(ctx context.Context, base []string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", IsolatedArgs(args...)...)
	cmd.Env = v.Env(base)
	winbatch.Quote(cmd)
	return cmd
}

func viewPaths(dir, out string) (*View, string, error) {
	out = strings.TrimRight(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	var paths []string
	rest := out
	for _, name := range []string{"objects", "index", "info/exclude", "info/attributes"} {
		before, after, ok := strings.Cut(rest, name+"\n")
		if !ok {
			return nil, "", errViewPaths
		}
		paths, rest = append(paths, before+name), after
	}
	end := strings.LastIndex(rest, "\n")
	if end <= 0 || !viewCommit.MatchString(rest[end+1:]) {
		return nil, "", errViewPaths
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, "", err
	}
	from := func(path string) string {
		if filepath.IsAbs(path) {
			return filepath.Clean(path)
		}
		return filepath.Join(dir, path)
	}
	return &View{tree: from(rest[:end]), objects: from(paths[0]), index: from(paths[1]), exclude: from(paths[2]), attrs: from(paths[3])}, rest[end+1:], nil
}

func viewConfig(listing string) (string, error) {
	values := map[string]string{}
	format := "sha1"
	for _, entry := range strings.Split(listing, "\x00") {
		key, value, given := strings.Cut(entry, "\n")
		if !given {
			value = "true"
		}
		switch name, kept := viewSettings[key]; {
		case kept && viewWord.MatchString(value):
			values[name] = value
		case key == "extensions.objectformat":
			format = strings.ToLower(value)
		}
	}
	version := "0"
	switch format {
	case "sha1":
	case "sha256":
		version = "1"
	default:
		return "", errViewFormat
	}
	var b strings.Builder
	b.WriteString("[core]\n\trepositoryformatversion = " + version + "\n\tbare = false\n")
	for _, name := range slices.Sorted(maps.Keys(values)) {
		b.WriteString("\t" + name + " = " + values[name] + "\n")
	}
	if version == "1" {
		b.WriteString("[extensions]\n\tobjectFormat = " + format + "\n")
	}
	return b.String(), nil
}

func viewIsSparse(config string) bool {
	return strings.Contains(config, "\tsparseCheckout = ") && !strings.Contains(config, "\tsparseCheckout = false\n")
}

func (v *View) patternFiles(listing string, read Reader) ([]string, error) {
	home, _ := os.UserHomeDir()
	personal := os.Getenv("XDG_CONFIG_HOME")
	if personal == "" && home != "" {
		personal = filepath.Join(home, ".config")
	}
	var files []string
	for _, f := range viewPatternFiles {
		path := ""
		switch {
		case strings.HasPrefix(listing, f.key+"\n") || strings.Contains(listing, "\x00"+f.key+"\n"):
			out, err := read(nil, "config", "-z", "--type=path", "--get", f.key)
			if err != nil {
				return nil, err
			}
			if path, _, _ = strings.Cut(out, "\x00"); path != "" && !filepath.IsAbs(path) {
				path = filepath.Join(v.tree, path)
			}
		case personal != "":
			path = filepath.Join(personal, "git", f.name)
		}
		files = append(files, path)
	}
	return files, nil
}

func (v *View) fill(ctx context.Context, commit, config string, patterns []string) error {
	for _, name := range []string{"refs", "info"} {
		if err := os.Mkdir(filepath.Join(v.folder, name), 0o700); err != nil {
			return err
		}
	}
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	pointed := config + "[core]\n"
	for i, f := range viewPatternFiles {
		name := "personal-" + f.name
		if patterns[i] != "" {
			if err := v.copyPatterns(patterns[i], name); err != nil {
				return err
			}
		}
		pointed += "\t" + f.setting + " = \"" + quoted.Replace(filepath.Join(v.folder, "info", name)) + "\"\n"
	}
	for name, body := range map[string]string{"HEAD": commit + "\n", "config": pointed} {
		if err := os.WriteFile(filepath.Join(v.folder, name), []byte(body), 0o600); err != nil {
			return err
		}
	}
	if err := v.copyPatterns(v.exclude, "exclude"); err != nil {
		return err
	}
	if err := v.copyPatterns(v.attrs, "attributes"); err != nil {
		return err
	}
	shared, err := filepath.Glob(filepath.Join(viewGlobEscape(filepath.Dir(v.index)), "sharedindex.*"))
	if err != nil || len(shared) > maxSharedIndexes {
		return errViewIndex
	}
	for _, path := range shared {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := v.copy(path, filepath.Base(path), maxIndexBytes); err != nil && !errors.Is(err, textfile.ErrNotExist) {
			return err
		}
	}
	info, err := os.Lstat(v.index)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(shared) == 0 && !viewIsSparse(config) {
		settings := config
		for _, name := range []string{"attributes", "personal-attributes"} {
			attributes, err := os.ReadFile(filepath.Join(v.folder, "info", name))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			settings += "\x00" + string(attributes)
		}
		v.kept = filepath.Join(filepath.Dir(v.folder), keptIndexName(v.index, settings, info))
		if v.copied, err = v.copy(v.kept, "index", maxIndexBytes); err == nil {
			return nil
		}
	}
	v.copied, err = v.copy(v.index, "index", maxIndexBytes)
	return err
}

func (v *View) copyPatterns(from, name string) error {
	path, err := filepath.EvalSymlinks(from)
	if err != nil {
		return nil
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	_, err = v.copy(path, filepath.Join("info", name), maxPatternBytes)
	if errors.Is(err, textfile.ErrOpen) || errors.Is(err, textfile.ErrTooLarge) {
		return nil
	}
	return err
}

func (v *View) copy(from, name string, limit int64) (time.Time, error) {
	to := filepath.Join(v.folder, name)
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return time.Time{}, err
	}
	info, err := textfile.CopyRegularNoFollow(out, from, limit)
	if closed := out.Close(); err == nil {
		err = closed
	}
	if err != nil {
		_ = os.Remove(to)
		return time.Time{}, err
	}
	if err := os.Chtimes(to, info.ModTime(), info.ModTime()); err != nil {
		return time.Time{}, err
	}
	written, err := os.Lstat(to)
	if err != nil {
		return time.Time{}, err
	}
	return written.ModTime(), nil
}

func viewGlobEscape(dir string) string {
	if filepath.Separator == '\\' {
		return dir
	}
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(dir)
}

func clearAbandonedViews(parent string, now time.Time) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		path, age := filepath.Join(parent, e.Name()), now.Sub(info.ModTime())
		view := strings.HasPrefix(e.Name(), viewPrefix)
		if (view || strings.HasPrefix(e.Name(), keptPrefix)) && age > viewAbandoned || view && age > viewStarting && readerGone(path) {
			_ = os.RemoveAll(path)
		}
	}
}

func readerGone(folder string) bool {
	file := filepath.Join(folder, viewLock+".lock")
	if _, err := os.Lstat(file); err != nil {
		return false
	}
	held, err := lock.HeldFile(file)
	return err == nil && !held
}
