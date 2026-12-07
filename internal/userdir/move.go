package userdir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

type Status string

const (
	Fresh       Status = "fresh"
	Earlier     Status = "earlier"
	Moved       Status = "moved"
	Current     Status = "current"
	Interrupted Status = "interrupted"
	Both        Status = "both"
	Blocked     Status = "blocked"
)

const markerName = LegacyName + ".moving"

type Place struct {
	Base    string
	Earlier string
	Current string
	Status  Status
	Problem string
	stray   bool
}

func (p Place) Stopped() bool { return p.marked() || p.stray || p.Status == Interrupted }

func isSelfLink(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return false
	}
	target, err := os.Readlink(path)
	return err == nil && target == filepath.Base(path)
}

var errNoExchange = errors.New("no atomic exchange here")

var swap = exchange

func (p Place) clearStray() {
	if isSelfLink(p.Current) {
		_ = os.Remove(p.Current)
	}
}

func (p Place) Finish() bool {
	switch p.Status {
	case Fresh, Current, Moved, Earlier:
	default:
		return false
	}
	cleared := p.marked() || p.stray
	p.clearStray()
	p.unmark()
	return cleared
}

func Places() ([]Place, error) {
	config, _ := ConfigHome()
	state, _ := StateHome()
	out := placesAt(config, state)
	if len(out) == 0 {
		return nil, errors.New("the user configuration and state directories could not be determined")
	}
	return out, nil
}

func (p Place) Rewrite(path string, back bool) string {
	from, to := LegacyName, Name
	if back {
		from, to = Name, LegacyName
	}
	if !filepath.IsAbs(path) {
		return path
	}
	base, err := os.Stat(p.Base)
	if err != nil {
		return path
	}
	clean := filepath.Clean(path)
	for a := clean; ; a = filepath.Dir(a) {
		parent := filepath.Dir(a)
		if parent == a {
			return path
		}
		if filepath.Base(a) != from {
			continue
		}
		if info, err := os.Stat(parent); err == nil && os.SameFile(info, base) {
			rel, err := filepath.Rel(a, clean)
			if err != nil {
				return path
			}
			return filepath.Join(parent, to, rel)
		}
	}
}

func (p Place) Under(path, name string) bool {
	back := name == Name
	if name != Name && name != LegacyName {
		return false
	}
	return p.Rewrite(path, back) != path
}

func placesAt(bases ...string) []Place {
	var out []Place
	var seen []os.FileInfo
	for _, base := range bases {
		if base == "" {
			continue
		}
		info, err := os.Stat(base)
		dup := false
		for _, s := range seen {
			dup = dup || (err == nil && os.SameFile(s, info))
		}
		if dup {
			continue
		}
		if err == nil {
			seen = append(seen, info)
		}
		out = append(out, PlaceAt(base))
	}
	return out
}

func renameProblem(err error) string {
	var le *os.LinkError
	if errors.As(err, &le) {
		err = le.Err
	}
	switch {
	case errors.Is(err, syscall.EXDEV):
		return "it is on another file system or is a mount point"
	case errors.Is(err, syscall.EBUSY):
		return "it is a mount point, or the system is using it"
	case errors.Is(err, os.ErrPermission):
		return "permission denied"
	case isSharingViolation(err):
		return "a file in it is open in another program"
	}
	return "the system said: " + err.Error()
}

func PlaceAt(base string) Place {
	p := Place{Base: base, Earlier: filepath.Join(base, LegacyName), Current: filepath.Join(base, Name)}
	blocked := func(why string) Place {
		p.Status, p.Problem = Blocked, why
		return p
	}
	p.stray = isSelfLink(p.Current)
	earlier, eerr := os.Lstat(p.Earlier)
	current, cerr := os.Lstat(p.Current)
	if p.stray {
		current, cerr = nil, os.ErrNotExist
	}
	if (eerr != nil && !errors.Is(eerr, os.ErrNotExist)) || (cerr != nil && !errors.Is(cerr, os.ErrNotExist)) {
		return blocked("it cannot be inspected")
	}
	if cerr == nil && !current.IsDir() {
		return blocked(p.Current + " is not a directory")
	}
	switch {
	case eerr != nil && cerr != nil:
		p.Status = Fresh
	case eerr != nil:
		p.Status = Current
		if p.marked() {
			p.Status = Interrupted
		}
	case linksToCurrent(base):
		if cerr != nil {
			return blocked(p.Earlier + " is a link to " + p.Current + ", which does not exist")
		}
		p.Status = Moved
	case earlier.Mode()&os.ModeSymlink != 0:
		return blocked(p.Earlier + " is a link to somewhere else; move what it points to yourself")
	case !earlier.IsDir():
		return blocked(p.Earlier + " is not a directory")
	case cerr == nil:
		p.Status = Both
		if p.marked() {
			p.Problem = "a move stopped between its steps, and " + p.Earlier + " was created again since. The files are in " + p.Current + "; " + p.Earlier + " holds only what was made there since. To finish: stop every loop's checks and the panel, move what is in " + p.Earlier + " into " + p.Current + ", remove the empty " + p.Earlier + ", then run keepgoing migrate --apply"
		}
	default:
		p.Status = Earlier
	}
	return p
}

func (p Place) marker() string { return filepath.Join(p.Base, markerName) }

func (p Place) marked() bool {
	info, err := os.Lstat(p.marker())
	return err == nil && info.Mode().IsRegular()
}

func (p Place) mark() error {
	f, err := os.OpenFile(p.marker(), os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

func (p Place) unmark() {
	if p.marked() {
		_ = os.Remove(p.marker())
	}
}

var betweenSteps func()

var ErrNoLink = errors.New("a symbolic link cannot be made here")

func (p Place) CanLink() error {
	probe := filepath.Join(p.Base, LegacyName+".linktest")
	_ = os.Remove(probe)
	if err := os.Symlink(".", probe); err != nil {
		return ErrNoLink
	}
	return os.Remove(probe)
}

func (p Place) Move() error {
	switch p.Status {
	case Fresh, Current, Moved:
		p.Finish()
		return nil
	case Earlier:
		p.clearStray()
		if err := p.CanLink(); err != nil {
			return err
		}
		if err := p.mark(); err != nil {
			return fmt.Errorf("could not write beside %s; nothing was moved", p.Earlier)
		}
		if err := os.Symlink(Name, p.Current); err == nil {
			if err := swap(p.Earlier, p.Current); err == nil {
				p.unmark()
				return nil
			}
			_ = os.Remove(p.Current)
		}
		if _, err := os.Lstat(p.Current); !errors.Is(err, os.ErrNotExist) {
			p.unmark()
			return fmt.Errorf("something is already at %s, so %s was not renamed; nothing was moved", p.Current, p.Earlier)
		}
		if err := os.Rename(p.Earlier, p.Current); err != nil {
			p.unmark()
			return fmt.Errorf("%s could not be renamed (%s); nothing was moved", p.Earlier, renameProblem(err))
		}
	case Interrupted:
	default:
		return fmt.Errorf("%s is not moved: %s", p.Earlier, p.describe())
	}
	if betweenSteps != nil {
		betweenSteps()
	}
	if err := os.Symlink(Name, p.Earlier); err != nil {
		if _, lerr := os.Lstat(p.Earlier); lerr == nil {
			return fmt.Errorf("%s was created again by another command during the move, so no link could be left there. Your files are in %s. Remove %s if it holds nothing you need, then run the move again", p.Earlier, p.Current, p.Earlier)
		}
		if rerr := os.Rename(p.Current, p.Earlier); rerr != nil {
			return fmt.Errorf("the files are now in %s, but no link could be left at %s, and they could not be put back", p.Current, p.Earlier)
		}
		p.unmark()
		return ErrNoLink
	}
	p.unmark()
	return nil
}

func InMoveOrder(places []Place, back bool) []Place {
	out := append([]Place(nil), places...)
	if back {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out
}

func (p Place) MoveBack() error {
	switch p.Status {
	case Fresh, Current, Earlier:
		p.Finish()
		return nil
	case Moved:
		if err := p.mark(); err != nil {
			return fmt.Errorf("could not write beside %s; nothing was moved", p.Current)
		}
		if err := swap(p.Earlier, p.Current); err == nil {
			if isSelfLink(p.Current) {
				_ = os.Remove(p.Current)
			}
			p.unmark()
			return nil
		}
		if err := os.Remove(p.Earlier); err != nil {
			p.unmark()
			return fmt.Errorf("the link %s could not be removed; nothing was moved", p.Earlier)
		}
	case Interrupted:
	default:
		return fmt.Errorf("%s is not moved back: %s", p.Current, p.describe())
	}
	if betweenSteps != nil {
		betweenSteps()
	}
	if _, err := os.Lstat(p.Earlier); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("something is already at %s, so %s was not renamed back; the files are in %s", p.Earlier, p.Current, p.Current)
	}
	if err := os.Rename(p.Current, p.Earlier); err != nil {
		if p.Status == Moved {
			if os.Symlink(Name, p.Earlier) == nil {
				p.unmark()
			}
		}
		return fmt.Errorf("%s could not be renamed (%s); the files are still there", p.Current, renameProblem(err))
	}
	p.unmark()
	return nil
}

func (p Place) describe() string {
	switch p.Status {
	case Both:
		if p.Problem != "" {
			return p.Problem
		}
		return "directories of both names exist (" + p.Earlier + " and " + p.Current + ")"
	case Blocked:
		return p.Problem
	}
	return string(p.Status)
}

func (p Place) Describe() string { return p.describe() }
