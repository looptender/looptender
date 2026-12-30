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

	"github.com/looptender/looptender/internal/textfile"
	"github.com/looptender/looptender/internal/userdir"
	"github.com/looptender/looptender/internal/winbatch"
)

const (
	ViewsDirName     = "git-reads"
	viewPrefix       = "read-"
	keptPrefix       = "index-"
	viewAbandoned    = 24 * time.Hour
	maxSharedIndexes = 64
	maxIndexBytes    = 512 << 20
)

type View struct {
	folder  string
	tree    string
	objects string
	index   string
	kept    string
	copied  time.Time

	borrowed bool
}

type Reader func(args ...string) (string, error)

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
}

func OpenView(ctx context.Context, dir string, read Reader) (*View, error) {
	out, err := read("rev-parse", "--git-path", "objects", "--git-path", "index", "--show-toplevel", "HEAD")
	if err != nil {
		return nil, err
	}
	v, commit, err := viewPaths(dir, out)
	if err != nil {
		return nil, err
	}
	listing, err := read("config", "--list", "-z")
	if err != nil {
		return nil, err
	}
	config, err := viewConfig(listing)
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
	if err := v.fill(ctx, commit, config); err != nil {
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
			return nil
		}
	}
	return err
}

func (v *View) Close() {
	if !v.borrowed {
		v.keepRefreshedIndex()
	}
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
	return append(IsolatedEnv(base), "GIT_DIR="+v.folder, "GIT_WORK_TREE="+v.tree, "GIT_OBJECT_DIRECTORY="+v.objects, "GIT_OPTIONAL_LOCKS=1")
}

func (v *View) Command(ctx context.Context, base []string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", IsolatedArgs(args...)...)
	cmd.Env = v.Env(base)
	winbatch.Quote(cmd)
	return cmd
}

func viewPaths(dir, out string) (*View, string, error) {
	out = strings.TrimRight(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	objects, rest, ok := strings.Cut(out, "objects\n")
	index, rest, found := strings.Cut(rest, "index\n")
	end := strings.LastIndex(rest, "\n")
	if !ok || !found || end <= 0 || !viewCommit.MatchString(rest[end+1:]) {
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
	return &View{tree: from(rest[:end]), objects: from(objects + "objects"), index: from(index + "index")}, rest[end+1:], nil
}

func viewConfig(listing string) (string, error) {
	values := map[string]string{}
	excludes, format := "", "sha1"
	for _, entry := range strings.Split(listing, "\x00") {
		key, value, given := strings.Cut(entry, "\n")
		if !given {
			value = "true"
		}
		switch name, kept := viewSettings[key]; {
		case kept && viewWord.MatchString(value):
			values[name] = value
		case key == "core.excludesfile" && given:
			excludes = value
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
	if excludes != "" {
		b.WriteString("\texcludesFile = \"" + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(excludes) + "\"\n")
	}
	if version == "1" {
		b.WriteString("[extensions]\n\tobjectFormat = " + format + "\n")
	}
	return b.String(), nil
}

func (v *View) fill(ctx context.Context, commit, config string) error {
	if err := os.Mkdir(filepath.Join(v.folder, "refs"), 0o700); err != nil {
		return err
	}
	for name, body := range map[string]string{"HEAD": commit + "\n", "config": config} {
		if err := os.WriteFile(filepath.Join(v.folder, name), []byte(body), 0o600); err != nil {
			return err
		}
	}
	shared, err := filepath.Glob(filepath.Join(viewGlobEscape(filepath.Dir(v.index)), "sharedindex.*"))
	if err != nil || len(shared) > maxSharedIndexes {
		return errViewIndex
	}
	for _, path := range shared {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := v.copy(path, filepath.Base(path)); err != nil && !errors.Is(err, textfile.ErrNotExist) {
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
	if len(shared) == 0 {
		v.kept = filepath.Join(filepath.Dir(v.folder), keptIndexName(v.index, config, info))
		if v.copied, err = v.copy(v.kept, "index"); err == nil {
			return nil
		}
	}
	v.copied, err = v.copy(v.index, "index")
	return err
}

func (v *View) copy(from, name string) (time.Time, error) {
	to := filepath.Join(v.folder, name)
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return time.Time{}, err
	}
	info, err := textfile.CopyRegularNoFollow(out, from, maxIndexBytes)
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
		ours := strings.HasPrefix(e.Name(), viewPrefix) || strings.HasPrefix(e.Name(), keptPrefix)
		if info, err := e.Info(); err == nil && ours && now.Sub(info.ModTime()) > viewAbandoned {
			_ = os.RemoveAll(filepath.Join(parent, e.Name()))
		}
	}
}
