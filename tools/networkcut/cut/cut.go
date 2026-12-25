package cut

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/lock"
)

const (
	MinLimit = time.Minute
	MaxLimit = 2 * time.Hour

	Anchor = "com.apple/looptender-networkcut"
	Rules  = "block return out quick on ! lo0 all\nblock drop in quick on ! lo0 all\n"

	ByTimeLimit   = "time_limit"
	ByStop        = "stop"
	ByFailedStart = "failed_start"

	pfctl     = "/sbin/pfctl"
	launchctl = "/bin/launchctl"

	armTimeout = 15 * time.Second
	lockName   = "networkcut"

	logMode fs.FileMode = 0o644
)

var (
	ErrNotVirtual = errors.New("this is not a virtual machine, so the network is never cut here")
	ErrNotAllowed = errors.New("this machine is not marked as disposable; run `networkcut allow` in the disposable machine first")
	ErrNotRoot    = errors.New("run this with sudo inside the disposable machine")
	ErrActive     = errors.New("a cut is active or was not cleaned up; run `networkcut stop` first")

	tokenPattern = regexp.MustCompile(`Token\s*:\s*([0-9]+)`)
)

type System interface {
	Virtual() (bool, error)
	MachineID() (string, error)
	Superuser() bool
	RootOwned(path string) error
	Run(name string, args ...string) (stdout, stderr string, err error)
	CopySelf(to string) error
	Now() time.Time
	Sleep(time.Duration)
}

type Paths struct {
	Dir   string
	Allow string
	Log   string
}

var DefaultPaths = Paths{
	Dir:   "/private/var/run/looptender-networkcut",
	Allow: "/private/etc/looptender-networkcut-disposable",
	Log:   "/private/var/log/looptender-networkcut.jsonl",
}

type State struct {
	Label     string    `json:"label"`
	StartedAt time.Time `json:"startedAt"`
	Until     time.Time `json:"until"`
	Token     string    `json:"token,omitempty"`
	Applied   bool      `json:"applied"`
}

type Entry struct {
	At    time.Time  `json:"at"`
	Event string     `json:"event"`
	Until *time.Time `json:"until,omitempty"`
	By    string     `json:"by,omitempty"`
}

type Cutter struct {
	System System
	Paths  Paths
}

func (c Cutter) state() string    { return filepath.Join(c.Paths.Dir, "state.json") }
func (c Cutter) watching() string { return filepath.Join(c.Paths.Dir, "watching") }
func (c Cutter) binary() string   { return filepath.Join(c.Paths.Dir, "networkcut") }
func (c Cutter) plist() string    { return filepath.Join(c.Paths.Dir, "watch.plist") }

func (c Cutter) virtualRoot() error {
	virtual, err := c.System.Virtual()
	if err != nil {
		return fmt.Errorf("%w (%v)", ErrNotVirtual, err)
	}
	if !virtual {
		return ErrNotVirtual
	}
	if !c.System.Superuser() {
		return ErrNotRoot
	}
	return nil
}

func (c Cutter) Allow() error {
	if err := c.virtualRoot(); err != nil {
		return err
	}
	id, err := c.machine()
	if err != nil {
		return err
	}
	return os.WriteFile(c.Paths.Allow, []byte(id+"\n"), 0o600)
}

func (c Cutter) machine() (string, error) {
	id, err := c.System.MachineID()
	if err != nil {
		return "", err
	}
	if id = strings.TrimSpace(id); id == "" {
		return "", errors.New("this machine reports no hardware identifier")
	}
	return id, nil
}

func (c Cutter) allowed() error {
	if err := c.virtualRoot(); err != nil {
		return err
	}
	if err := c.System.RootOwned(c.Paths.Allow); err != nil {
		return fmt.Errorf("%w (%v)", ErrNotAllowed, err)
	}
	marked, err := os.ReadFile(c.Paths.Allow)
	if err != nil {
		return fmt.Errorf("%w (%v)", ErrNotAllowed, err)
	}
	id, err := c.machine()
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(marked)) != id {
		return fmt.Errorf("%w (the mark belongs to another machine)", ErrNotAllowed)
	}
	return nil
}

func (c Cutter) Allowed() error { return c.allowed() }

func (c Cutter) Cut(limit time.Duration) (State, error) {
	if err := c.allowed(); err != nil {
		return State{}, err
	}
	if limit < MinLimit || limit > MaxLimit {
		return State{}, fmt.Errorf("the time limit must be from %s to %s", MinLimit, MaxLimit)
	}
	if err := os.MkdirAll(c.Paths.Dir, 0o700); err != nil {
		return State{}, err
	}
	held, err := lock.AcquireNamed(c.Paths.Dir, lockName)
	if err != nil {
		return State{}, err
	}
	defer held.Release()
	if _, err := os.Lstat(c.state()); !errors.Is(err, fs.ErrNotExist) {
		return State{}, ErrActive
	}
	main, _, err := c.System.Run(pfctl, "-s", "rules")
	if err != nil {
		return State{}, fmt.Errorf("read the packet filter's rules: %w", err)
	}
	if !strings.Contains(main, `anchor "com.apple/*"`) {
		return State{}, errors.New("the packet filter does not load the com.apple anchor, so the cut would have no effect")
	}
	now := c.System.Now().UTC()
	st := State{Label: fmt.Sprintf("looptender.networkcut.%d", now.UnixNano()), StartedAt: now, Until: now.Add(limit)}
	if err := c.save(st); err != nil {
		return State{}, err
	}
	if err := c.arm(st); err != nil {
		return State{}, errors.Join(fmt.Errorf("nothing was cut, because the automatic restore did not start: %w", err), c.restore(ByFailedStart))
	}
	if err := c.apply(&st); err != nil {
		return State{}, errors.Join(fmt.Errorf("the cut failed: %w", err), c.restore(ByFailedStart))
	}
	if err := c.log(Entry{At: c.System.Now().UTC(), Event: "cut", Until: &st.Until}); err != nil {
		return State{}, errors.Join(fmt.Errorf("the cut could not be recorded: %w", err), c.restore(ByFailedStart))
	}
	return st, nil
}

func (c Cutter) arm(st State) error {
	if err := os.Remove(c.watching()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := c.System.CopySelf(c.binary()); err != nil {
		return err
	}
	if err := os.WriteFile(c.plist(), []byte(watchJob(st.Label, c.binary())), 0o600); err != nil {
		return err
	}
	if _, stderr, err := c.System.Run(launchctl, "bootstrap", "system", c.plist()); err != nil {
		return fmt.Errorf("launchctl bootstrap: %w: %s", err, strings.TrimSpace(stderr))
	}
	for waited := time.Duration(0); waited < armTimeout; waited += 100 * time.Millisecond {
		if b, err := os.ReadFile(c.watching()); err == nil && string(b) == st.Label {
			return nil
		}
		c.System.Sleep(100 * time.Millisecond)
	}
	return errors.New("the restore job did not report that it is running")
}

func (c Cutter) apply(st *State) error {
	stdout, stderr, err := c.System.Run(pfctl, "-E")
	if m := tokenPattern.FindStringSubmatch(stdout + "\n" + stderr); m != nil {
		st.Token = m[1]
		if err := c.save(*st); err != nil {
			return err
		}
	}
	if err != nil {
		return fmt.Errorf("enable the packet filter: %w", err)
	}
	rules := filepath.Join(c.Paths.Dir, "rules.conf")
	if err := os.WriteFile(rules, []byte(Rules), 0o600); err != nil {
		return err
	}
	if _, stderr, err := c.System.Run(pfctl, "-a", Anchor, "-f", rules); err != nil {
		return fmt.Errorf("load the rule: %w: %s", err, strings.TrimSpace(stderr))
	}
	if _, stderr, err := c.System.Run(pfctl, "-F", "states"); err != nil {
		return fmt.Errorf("end open connections: %w: %s", err, strings.TrimSpace(stderr))
	}
	loaded, err := c.loaded()
	if err != nil {
		return err
	}
	info, _, err := c.System.Run(pfctl, "-s", "info")
	if err != nil {
		return fmt.Errorf("read the packet filter's status: %w", err)
	}
	if !loaded || !strings.Contains(info, "Status: Enabled") {
		return errors.New("the packet filter does not show the rule in force")
	}
	st.Applied = true
	return c.save(*st)
}

func (c Cutter) loaded() (bool, error) {
	rules, stderr, err := c.System.Run(pfctl, "-a", Anchor, "-s", "rules")
	if err != nil {
		return false, fmt.Errorf("read the rule: %w: %s", err, strings.TrimSpace(stderr))
	}
	return strings.TrimSpace(rules) != "", nil
}

func (c Cutter) Stop() error {
	if err := c.virtualRoot(); err != nil {
		return err
	}
	return c.lockedRestore(ByStop)
}

func (c Cutter) lockedRestore(by string) error {
	if err := os.MkdirAll(c.Paths.Dir, 0o700); err != nil {
		return err
	}
	held, err := lock.AcquireNamed(c.Paths.Dir, lockName)
	if err != nil {
		return err
	}
	defer held.Release()
	return c.restore(by)
}

func (c Cutter) restore(by string) error {
	st, loadErr := c.load()
	if _, stderr, err := c.System.Run(pfctl, "-a", Anchor, "-F", "rules"); err != nil {
		return fmt.Errorf("remove the rule: %w: %s", err, strings.TrimSpace(stderr))
	}
	loaded, err := c.loaded()
	if err != nil {
		return err
	}
	if loaded {
		return errors.New("the rule is still in force")
	}
	if errors.Is(loadErr, fs.ErrNotExist) {
		return nil
	}
	var notes []error
	if st.Token != "" {
		if _, stderr, err := c.System.Run(pfctl, "-X", st.Token); err != nil {
			notes = append(notes, fmt.Errorf("the network is back, but the packet filter stayed enabled without a rule: %w: %s", err, strings.TrimSpace(stderr)))
		}
	}
	if st.Applied || st.Token != "" || loadErr != nil {
		if err := c.log(Entry{At: c.System.Now().UTC(), Event: "restored", By: by}); err != nil {
			notes = append(notes, fmt.Errorf("the network is back, but that was not recorded: %w", err))
		}
	}
	if err := os.Remove(c.state()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(append(notes, err)...)
	}
	if st.Label != "" {
		c.System.Run(launchctl, "bootout", "system/"+st.Label)
	}
	return errors.Join(notes...)
}

func (c Cutter) Watch() error {
	announced := false
	for {
		st, err := c.load()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		now := c.System.Now()
		if err != nil || !now.Before(st.Until) || now.Before(st.StartedAt) {
			if c.lockedRestore(ByTimeLimit); !c.active() {
				return nil
			}
		} else if !announced {
			announced = os.WriteFile(c.watching(), []byte(st.Label), 0o600) == nil
		}
		c.System.Sleep(time.Second)
	}
}

func (c Cutter) active() bool {
	_, err := os.Lstat(c.state())
	return !errors.Is(err, fs.ErrNotExist)
}

func (c Cutter) Status() (State, bool, error) {
	st, err := c.load()
	if errors.Is(err, fs.ErrNotExist) {
		return State{}, false, nil
	}
	return st, err == nil, err
}

func (c Cutter) load() (State, error) {
	b, err := os.ReadFile(c.state())
	if err != nil {
		return State{}, err
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return State{}, fmt.Errorf("the cut's own record is damaged: %w", err)
	}
	return st, nil
}

func (c Cutter) save(st State) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp := c.state() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.state())
}

func (c Cutter) log(e Entry) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := openLog(c.Paths.Log)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return errors.Join(err, f.Close())
}

func openLog(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_APPEND|os.O_WRONLY, logMode)
	if err == nil {
		if err := f.Chmod(logMode); err != nil {
			return nil, errors.Join(err, f.Close())
		}
		return f, nil
	}
	if !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	named, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !named.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	f, err = os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	if !os.SameFile(named, opened) {
		return nil, errors.Join(fmt.Errorf("%s was replaced while it was opened", path), f.Close())
	}
	return f, nil
}

func ParseLimit(minutes string) (time.Duration, error) {
	n, err := strconv.Atoi(minutes)
	if err != nil {
		return 0, errors.New("--minutes needs a whole number")
	}
	return time.Duration(n) * time.Minute, nil
}

func watchJob(label, binary string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>` + label + `</string>
  <key>ProgramArguments</key><array><string>` + binary + `</string><string>watch</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
  <key>ThrottleInterval</key><integer>1</integer>
</dict>
</plist>
`
}
