package userdir

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

const (
	Name       = "looptender"
	LegacyName = "keepgoing"
)

func ConfigHome() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(base) {
		return "", errors.New("the user configuration directory is not an absolute path")
	}
	return base, nil
}

func StateHome() (string, error) {
	switch runtime.GOOS {
	case "darwin":
		return os.UserConfigDir()
	case "windows":
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return d, nil
		}
		return os.UserConfigDir()
	}
	if d := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(d) {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "state"), nil
}

var Entries = []string{"registry", "routes.yaml", "loops", "sessions", "panel", "accounts"}

func NameIn(bases ...string) string {
	for _, base := range bases {
		if betweenMoveSteps(base) {
			return Name
		}
	}
	for _, base := range bases {
		if linksToCurrent(base) {
			continue
		}
		if found, unknown := earlierEntry(base); found != "" || unknown {
			return LegacyName
		}
	}
	return Name
}

func betweenMoveSteps(base string) bool {
	if base == "" {
		return false
	}
	if info, err := os.Lstat(filepath.Join(base, markerName)); err != nil || !info.Mode().IsRegular() {
		return false
	}
	if _, err := os.Lstat(filepath.Join(base, LegacyName)); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	info, err := os.Lstat(filepath.Join(base, Name))
	return err == nil && info.IsDir()
}

func linksToCurrent(base string) bool {
	if base == "" {
		return false
	}
	link := filepath.Join(base, LegacyName)
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return false
	}
	target, err := os.Readlink(link)
	if err != nil {
		return false
	}
	return target == Name || filepath.Clean(target) == filepath.Join(base, Name)
}

func earlierEntry(base string) (found string, unknown bool) {
	if base == "" {
		return "", false
	}
	dir := filepath.Join(base, LegacyName)
	info, err := os.Lstat(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "", false
	case err != nil:
		return "", true
	case !info.IsDir() && info.Mode()&os.ModeSymlink == 0:
		return "", false
	}
	for _, name := range Entries {
		_, err := os.Lstat(filepath.Join(dir, name))
		switch {
		case err == nil:
			return filepath.Join(dir, name), false
		case !errors.Is(err, os.ErrNotExist):
			return "", true
		}
	}
	return "", false
}

func DirName() string {
	config, _ := ConfigHome()
	state, _ := StateHome()
	return NameIn(config, state)
}

func Config(elem ...string) (string, error) {
	base, err := ConfigHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(append([]string{base, DirName()}, elem...)...), nil
}

func State(elem ...string) (string, error) {
	base, err := StateHome()
	if err != nil || base == "" {
		return "", errors.New("no user state directory")
	}
	return filepath.Join(append([]string{base, DirName()}, elem...)...), nil
}

type Found struct {
	Name    string
	Used    []string
	Unread  []string
	Unknown []string
	Linked  []string
}

var unread = []string{"registry", "routes.yaml"}

func Look() Found {
	config, _ := ConfigHome()
	state, _ := StateHome()
	f := Found{Name: NameIn(config, state)}
	other := LegacyName
	if f.Name == LegacyName {
		other = Name
	}
	seen := map[string]bool{}
	for _, base := range []string{config, state} {
		if base == "" || seen[base] {
			continue
		}
		seen[base] = true
		if _, unknown := earlierEntry(base); unknown {
			blocked := filepath.Join(base, LegacyName)
			if _, err := os.Lstat(blocked); err != nil {
				blocked = base
			}
			f.Unknown = append(f.Unknown, blocked)
		}
		for _, name := range Entries {
			if p := filepath.Join(base, f.Name, name); exists(p) {
				f.Used = append(f.Used, p)
			}
		}
		if sameDirectory(filepath.Join(base, f.Name), filepath.Join(base, other)) {
			f.Linked = append(f.Linked, base)
			continue
		}
		for _, name := range unread {
			if p := filepath.Join(base, other, name); exists(p) {
				f.Unread = append(f.Unread, p)
			}
		}
	}
	return f
}

func sameDirectory(a, b string) bool {
	ia, err := os.Stat(a)
	if err != nil || !ia.IsDir() {
		return false
	}
	ib, err := os.Stat(b)
	return err == nil && os.SameFile(ia, ib)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
