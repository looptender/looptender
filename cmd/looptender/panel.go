package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/looptender/looptender/internal/control"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	panelRecordName  = "panel.json"
	panelSocketName  = "panel.sock"
	panelOpenLock    = "panel-open"
	panelServerLock  = "panel-server"
	panelDefaultIdle = 30 * time.Minute
	panelMinIdle     = time.Minute
	panelMaxIdle     = 24 * time.Hour
	panelOpenTTL     = 30 * time.Second
	panelStartWait   = 10 * time.Second
	panelOpenerEnv   = envvar.Prefix + string(envvar.PanelOpener)
)

type panelRecord struct {
	SchemaVersion  int       `json:"schemaVersion"`
	PID            int       `json:"pid"`
	Port           int       `json:"port"`
	StartedAt      time.Time `json:"startedAt"`
	IdleSeconds    int       `json:"idleSeconds"`
	Instance       string    `json:"instance"`
	Registry       string    `json:"registry"`
	Version        string    `json:"version"`
	Changes        bool      `json:"changes,omitempty"`
	Controls       bool      `json:"controls,omitempty"`
	BuildAuthority string    `json:"buildAuthority,omitempty"`
	Caller         string    `json:"caller,omitempty"`
}

const (
	panelReadOnly = iota
	panelControlsMode
	panelFullMode
)

func (r panelRecord) mode() int {
	switch {
	case r.Changes:
		return panelFullMode
	case r.Controls:
		return panelControlsMode
	}
	return panelReadOnly
}

func panelCallerHash() string {
	t, marked := os.Getenv("BB_THREAD_ID"), os.Getenv(control.SupervisedLoopVar)
	if t == "" && marked == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("looptender panel caller\n" + t + "\n" + marked))
	return hex.EncodeToString(sum[:16])
}

var (
	panelInstancePattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
	panelKeyPattern      = regexp.MustCompile(`^l[0-9a-f]{12}$`)
	panelCodePattern     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	panelLaunchPattern   = regexp.MustCompile(`^open-[0-9a-f]{32}\.html$`)
)

var panelSupported = func() bool { return runtime.GOOS != "windows" }

func panelSocketLimit() int {
	switch runtime.GOOS {
	case "darwin", "freebsd", "openbsd", "netbsd", "dragonfly":
		return 103
	default:
		return 107
	}
}

var (
	panelStateBase  = userdir.StateHome
	panelLegacyBase = userdir.ConfigHome
)

func panelDirName() string {
	state, _ := panelStateBase()
	config, _ := panelLegacyBase()
	return userdir.NameIn(config, state)
}

func panelDirectory(path string) (string, error) {
	bad := errors.New("the panel directory must be a private path outside Git checkouts")
	if path == "" {
		base, err := panelStateBase()
		if err != nil {
			return "", bad
		}
		path = filepath.Join(base, panelDirName(), "panel")
		if other := panelRunningUnderOtherName(base); other != "" {
			path = other
		}
	}
	return panelPrivateDirectory(path, bad)
}

func panelRunningUnderOtherName(base string) string {
	name, other := panelDirName(), userdir.LegacyName
	if name == userdir.LegacyName {
		other = userdir.Name
	}
	running := func(dir string) bool {
		held, err := lock.Held(dir, panelServerLock)
		return err == nil && held
	}
	candidate := filepath.Join(base, other, "panel")
	if running(candidate) && !running(filepath.Join(base, name, "panel")) {
		return candidate
	}
	return ""
}

func panelServerUnderOtherName(dir string) string {
	base, err := panelStateBase()
	if err != nil {
		return ""
	}
	for _, name := range []string{userdir.Name, userdir.LegacyName} {
		candidate := filepath.Join(base, name, "panel")
		if session.CleanPath(candidate) == session.CleanPath(dir) {
			continue
		}
		if held, err := lock.Held(candidate, panelServerLock); err == nil && held {
			return candidate
		}
	}
	return ""
}

func panelSameDefaultRegistry(a, b string) bool {
	base, err := panelLegacyBase()
	if err != nil {
		return false
	}
	defaults := map[string]bool{}
	for _, name := range []string{userdir.Name, userdir.LegacyName} {
		if p, err := canonicalFuturePath(filepath.Join(base, name, "registry")); err == nil {
			defaults[p] = true
		}
	}
	return defaults[a] && defaults[b]
}

const panelLegacyNotice = "A panel started by an earlier build is running at %s; looptender panel stop ends it."

func panelLegacy() (string, bool) {
	base, err := panelLegacyBase()
	if err != nil {
		return "", false
	}
	now, err := panelStateBase()
	if err != nil {
		return "", false
	}
	legacy := filepath.Join(base, userdir.LegacyName, "panel")
	if session.CleanPath(legacy) == session.CleanPath(filepath.Join(now, panelDirName(), "panel")) {
		return "", false
	}
	if info, err := os.Lstat(legacy); err != nil || !info.IsDir() || registry.CheckDirectory(legacy) != nil {
		return "", false
	}
	return legacy, true
}

func panelLegacyRunning() (string, bool) {
	legacy, ok := panelLegacy()
	if !ok {
		return "", false
	}
	if _, err := os.Lstat(filepath.Join(legacy, panelServerLock+".lock")); err != nil {
		return "", false
	}
	return legacy, panelServerHeld(legacy)
}

func panelRetireLegacy() (string, bool) {
	legacy, ok := panelLegacy()
	if !ok {
		return "", false
	}
	stopped := false
	if panelServerHeld(legacy) {
		if _, err := panelControl(context.Background(), legacy, panelRequest{Op: "stop"}); err != nil {
			return "", false
		}
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if !panelServerHeld(legacy) {
				stopped = true
				break
			}
		}
		if !stopped {
			return "", false
		}
	}
	panelRemoveLeftovers(legacy)
	for _, name := range []string{panelOpenLock + ".lock", panelServerLock + ".lock"} {
		_ = os.Remove(filepath.Join(legacy, name))
	}
	_ = os.Remove(legacy)
	return legacy, stopped
}

func panelPrivateDirectory(path string, bad error) (string, error) {
	dir, err := canonicalFuturePath(path)
	if err != nil {
		return "", bad
	}
	for p := dir; ; p = filepath.Dir(p) {
		if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil || !errors.Is(err, os.ErrNotExist) {
			return "", bad
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	if registry.CheckDirectory(dir) != nil {
		return "", bad
	}
	if n, limit := len(filepath.Join(dir, panelSocketName)), panelSocketLimit(); n > limit {
		return "", fmt.Errorf("the panel directory's path is too long for a local socket (%d characters, at most %d); pass a shorter --panel-directory", n, limit)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", bad
	}
	if registry.CheckDirectory(dir) != nil {
		return "", bad
	}
	return dir, nil
}

func readPanelRecord(dir string) (panelRecord, bool) {
	var rec panelRecord
	path := filepath.Join(dir, panelRecordName)
	info, err := snapshot.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return rec, false
	}
	f, err := snapshot.Open(path)
	if err != nil {
		return rec, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(b) > 4096 || json.Unmarshal(b, &rec) != nil {
		return panelRecord{}, false
	}
	if !validPanelRecord(rec) {
		return panelRecord{}, false
	}
	return rec, true
}

func writePanelRecord(dir string, rec panelRecord) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".panel-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(append(b, '\n')); err == nil {
		err = f.Chmod(0o600)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return snapshot.Replace(f.Name(), filepath.Join(dir, panelRecordName))
}

type panelRequest struct {
	CallerKind string    `json:"callerKind,omitempty"`
	Caller     string    `json:"caller,omitempty"`
	Op         string    `json:"op"`
	Key        string    `json:"key,omitempty"`
	File       bool      `json:"file,omitempty"`
	At         time.Time `json:"at"`
}

const (
	panelRequestMaxAge = 2 * time.Second
	panelControlWait   = 3 * time.Second
)

type panelReply struct {
	OK                   bool         `json:"ok"`
	Error                string       `json:"error,omitempty"`
	Address              string       `json:"address,omitempty"`
	File                 string       `json:"file,omitempty"`
	Record               *panelRecord `json:"record,omitempty"`
	IdleRemainingSeconds int          `json:"idleRemainingSeconds,omitempty"`
	SinceUseSeconds      int          `json:"sinceUseSeconds,omitempty"`
}

func panelControl(ctx context.Context, dir string, req panelRequest) (panelReply, error) {
	var reply panelReply
	ctx, cancel := context.WithTimeout(ctx, panelControlWait)
	defer cancel()
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(dir, panelSocketName))
	if err != nil {
		return reply, errors.New("the panel did not answer on its private socket")
	}
	defer c.Close()
	deadline, _ := ctx.Deadline()
	_ = c.SetDeadline(deadline)
	req.At = time.Now()
	if err := json.NewEncoder(c).Encode(req); err != nil {
		return reply, errors.New("the panel did not accept the request")
	}
	if json.NewDecoder(io.LimitReader(c, 4096)).Decode(&reply) != nil {
		return panelReply{}, errors.New("the panel's answer could not be read")
	}
	if !reply.OK {
		if reply.Error == "" {
			reply.Error = "the panel refused the request"
		}
		return reply, errors.New(reply.Error)
	}
	return reply, nil
}

type panelPresence int

const (
	panelAbsent panelPresence = iota
	panelRunning
	panelNotAnswering
)

func panelServerHeld(dir string) bool {
	lk, err := lock.AcquireNamed(dir, panelServerLock)
	if err == nil {
		_ = lk.Release()
		return false
	}
	return errors.Is(err, lock.ErrHeld)
}

func validPanelRecord(rec panelRecord) bool {
	return rec.SchemaVersion == 1 && rec.PID > 0 && rec.Port >= 1 && rec.Port <= 65535 && !rec.StartedAt.IsZero() && rec.IdleSeconds > 0 && panelInstancePattern.MatchString(rec.Instance)
}

func panelFind(ctx context.Context, dir string) (panelPresence, panelRecord) {
	for attempt := 0; ; attempt++ {
		if !panelServerHeld(dir) {
			return panelAbsent, panelRecord{}
		}
		reply, err := panelControl(ctx, dir, panelRequest{Op: "status"})
		if err == nil && reply.Record != nil && validPanelRecord(*reply.Record) {
			return panelRunning, *reply.Record
		}
		if attempt == 2 || ctx.Err() != nil {
			return panelNotAnswering, panelRecord{}
		}
		time.Sleep(60 * time.Millisecond)
	}
}

func panelLive(ctx context.Context, dir string) (panelRecord, bool) {
	presence, rec := panelFind(ctx, dir)
	return rec, presence == panelRunning
}

func acquirePanelOpenLock(ctx context.Context, dir string) (*lock.Lock, error) {
	deadline := time.Now().Add(panelStartWait + 5*time.Second)
	for {
		lk, err := lock.AcquireNamed(dir, panelOpenLock)
		if err == nil {
			return lk, nil
		}
		if !errors.Is(err, lock.ErrHeld) || time.Now().After(deadline) || ctx.Err() != nil {
			return nil, errors.New("another looptender panel command is still running")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

type panelOptions struct {
	dir        string
	registry   string
	idle       time.Duration
	refresh    time.Duration
	staleAfter time.Duration
	offline    bool
	changes    bool
	controls   bool
	studioDir  string
}

func panelServerEnvironment() []string {
	env := []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
	for _, name := range []string{"BB_THREAD_ID", control.SupervisedLoopVar, "HOME", "USER", "LOGNAME", "TMPDIR", "TZ", "LANG", "LC_ALL", "LC_CTYPE", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	return env
}

const panelNotAnsweringText = "the panel is running but not answering. Try again in a moment; looptender panel status says whether it has recovered"

func panelEnsure(ctx context.Context, o panelOptions) (panelRecord, bool, error) {
	deadline := time.Now().Add(panelStartWait)
	for {
		presence, rec := panelFind(ctx, o.dir)
		if presence == panelRunning {
			return rec, false, nil
		}
		if presence == panelAbsent {
			break
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return panelRecord{}, false, errors.New(panelNotAnsweringText)
		}
		time.Sleep(100 * time.Millisecond)
	}
	panelRemoveLeftovers(o.dir)
	exe, err := os.Executable()
	if err != nil {
		return panelRecord{}, false, errors.New("cannot find this executable to start the panel")
	}
	registryDir, err := registryDirectory(o.registry)
	if err != nil {
		return panelRecord{}, false, errors.New("registry directory unavailable")
	}
	args := []string{"__panel-server", "--panel-directory", o.dir, "--directory", registryDir, "--idle", o.idle.String(), "--refresh", o.refresh.String(), "--stale-after", o.staleAfter.String()}
	if o.offline {
		args = append(args, "--offline")
	}
	if o.changes {
		args = append(args, "--allow-changes")
	} else if o.controls {
		args = append(args, "--controls")
	}
	if o.studioDir != "" {
		args = append(args, "--studio-dir", o.studioDir)
	}
	cmd := exec.Command(exe, args...)
	if err := detachDaemon(cmd); err != nil {
		return panelRecord{}, false, errors.New("cannot start a background process on this platform")
	}
	cmd.Env = panelServerEnvironment()
	cmd.Dir = o.dir
	panelCloseInheritedOnExec()
	if err := cmd.Start(); err != nil {
		return panelRecord{}, false, errors.New("cannot start the panel")
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	deadline = time.Now().Add(panelStartWait)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		if presence, rec := panelFind(ctx, o.dir); presence == panelRunning {
			return rec, rec.PID == cmd.Process.Pid, nil
		}
		select {
		case <-exited:
			if rec, ok := panelLive(ctx, o.dir); ok {
				return rec, false, nil
			}
			return panelRecord{}, false, errors.New("the panel exited while starting")
		case <-time.After(50 * time.Millisecond):
		}
	}
	_ = cmd.Process.Kill()
	return panelRecord{}, false, errors.New("the panel did not answer within 10 seconds")
}

func panelRemoveLeftovers(dir string) {
	_ = snapshot.Remove(filepath.Join(dir, panelRecordName))
	_ = os.Remove(filepath.Join(dir, panelSocketName))
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if panelLaunchPattern.MatchString(e.Name()) {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
}

func panelRequestOpening(ctx context.Context, dir string, rec panelRecord, key string, asFile bool) (string, error) {
	if !panelReuseAllowed(rec) {
		return "", errors.New("caller authority differs: this panel can change loops for whoever started it, and that is not this caller; explicitly stop and restart the panel")
	}

	reply, err := panelControl(ctx, dir, panelRequest{Op: "open", Key: key, File: asFile, CallerKind: panelCallerKind(), Caller: panelCallerHash()})
	if err != nil {
		return "", err
	}
	bad := errors.New("the panel's answer was not an opening for this page")
	if !asFile {
		code, ok := strings.CutPrefix(reply.Address, "http://127.0.0.1:"+strconv.Itoa(rec.Port)+"/open/")
		if !ok || !panelCodePattern.MatchString(code) || reply.File != "" {
			return "", bad
		}
		return reply.Address, nil
	}
	if !panelLaunchPattern.MatchString(reply.File) || reply.Address != "" {
		return "", bad
	}
	path := filepath.Join(dir, reply.File)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return "", bad
	}
	return path, nil
}

func panelLoopKey(registryDir, value string) (string, error) {
	if panelKeyPattern.MatchString(value) {
		return value, nil
	}
	dir, err := registryDirectory(registryDir)
	if err != nil {
		return "", errors.New("registry directory unavailable")
	}
	f, err := registry.Load(dir)
	if err != nil {
		return "", errors.New("the registry could not be read")
	}
	var found []string
	for _, entry := range f.Entries {
		if entry.ID == value {
			return dockKey(entry.ID), nil
		}
		if entry.Loop == value {
			found = append(found, entry.ID)
		}
	}
	switch len(found) {
	case 0:
		return "", errors.New("no registered loop has that name; see looptender panel list")
	case 1:
		return dockKey(found[0]), nil
	}
	return "", errors.New("more than one registered loop has that name; pass its registration ID from looptender registry list")
}

const panelUsage = `Usage: looptender panel [--loop NAME [--work] | --account ID] [--studio-dir DIR] [--no-open] [--idle 30m] [--allow-changes] [--directory private-registry]
       looptender panel status [--json]
       looptender panel stop
       looptender panel list [--json] [--directory private-registry]

Open Looptender Studio, the pages about every registered loop, in your
browser; --loop opens that loop and --account opens that account on Studio's
Accounts page, where sign-in is offered. The panel's background process, for this computer only, is started when
none is running and stops by itself when unused. The page can pause, stop and resume
loops, each after a review and a confirmation; --read-only opens one that cannot. --allow-changes
also enables reviewed changes to accounts, routes and send allowances, and offers
provider sign-in and quota reads. Opening an account page does not start sign-in.
Use --work with --loop to see that loop and its lanes in Work. To change a loop's
private build, use looptender build replace or looptender build undo from your own
terminal. Starting or closing Studio leaves supervision unchanged.
--studio-dir serves a directory of Studio files for a panel this command starts
(a running panel keeps its own).

The old panel page is gone on macOS and Linux, and --classic is refused. To edit
accounts or routes, run looptender studio --allow-changes from your own terminal.

On Windows, Studio is read-only and runs in this terminal until Ctrl-C: it
prints an address to open, and status, stop and --allow-changes are refused.`

const studioUsage = `Usage: looptender studio [--loop NAME [--work] | --account ID] [--studio-dir DIR] [--no-open] [--idle 30m] [--allow-changes] [--directory private-registry]
       looptender studio status [--json]
       looptender studio stop
       looptender studio list [--json] [--directory private-registry]
       looptender studio remote <status|enable|serve|pair|devices|revoke|off|forget>

Open Looptender Studio, the pages about every registered loop, in your
browser; --loop opens that loop and --account opens that account on Studio's
Accounts page, where sign-in is offered. The background process, for this computer only, is started when
none is running and stops by itself when unused. The page can pause, stop and resume
loops, each after a review and a confirmation; --read-only opens one that cannot. --allow-changes
also enables reviewed changes to accounts, routes and send allowances, and offers
provider sign-in and quota reads. Opening an account page does not start sign-in.
Use --work with --loop to see that loop and its lanes in Work. To change a loop's
private build, use looptender build replace or looptender build undo from your own
terminal. Starting or closing Studio leaves supervision unchanged.
--studio-dir serves a directory of Studio files for a process this command starts
(a running one keeps its own).

studio remote reaches Studio from your own devices over your tailnet with passkeys.
The old panel page is gone on macOS and Linux, and --classic is refused.

On Windows, Studio is read-only and runs in this terminal until Ctrl-C: it
prints an address to open, and status, stop and --allow-changes are refused.`

const panelFullModeNotice = "Pause, stop and resume each require review. To replace a loop's private build or undo that, run looptender build replace or looptender build undo from your own terminal."

const panelClassicGone = "--classic: the old panel page is gone on macOS and Linux, so nothing was opened. looptender panel opens Looptender Studio, with the same --loop and --account. To edit accounts or routes there, run looptender studio --allow-changes from your own terminal. looptender build list, replace and undo cover the old Versions page."

const panelEarlierBuildNotice = "The running panel is from an earlier build and cannot open Studio's Accounts page directly, so this opens Studio. Run looptender panel stop, then this command again, to land on Accounts."

const panelEarlierAccountNotice = "The running panel is from an earlier build and cannot open one account directly, so this opens Studio's Accounts page. Run looptender panel stop, then this command again, to land on that account."

const panelEarlierRefusal = "not a panel page key"

func panelOpeningOrStudio(open func(key string) (string, error), key string) (string, string, error) {
	accounts := studioOpeningKey(studioAccountsPage)
	work := studioOpeningKey(studioWorkPage) + "/"
	opening, err := open(key)
	for err != nil && err.Error() == panelEarlierRefusal {
		switch {
		case strings.HasPrefix(key, work):
			key = studioOpeningKey(strings.TrimPrefix(key, work))
		case strings.HasPrefix(key, accounts+"/"):
			key = accounts
		case key == accounts:
			key = studioOpenKey
		default:
			return opening, "", err
		}
		if opening, err = open(key); err == nil {
			return opening, key, nil
		}
	}
	return opening, "", err
}

func studioOpeningKey(page string) string {
	if page == "" {
		return studioOpenKey
	}
	return studioOpenKey + "/" + page
}

func panelCommand(e env, args []string) int {
	return runPanelCommand(e, args, "panel")
}

func runPanelCommand(e env, args []string, name string) int {
	if len(args) > 0 {
		switch args[0] {
		case "status":
			return panelStatusCommand(e, args[1:])
		case "stop":
			return panelStopCommand(e, args[1:])
		case "list":
			return panelListCommand(e, args[1:])
		case "notify":
			return panelNotifyCommand(e, args[1:])
		}
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	loop := fs.String("loop", "", "open this loop's page: its name, registration ID or key")
	work := fs.Bool("work", false, "with --loop, open Studio's Work page on that loop and its lanes")
	account := fs.String("account", "", "open this account on Studio's Accounts page; does not start sign-in")
	noOpen := fs.Bool("no-open", false, "print the opening address and do not start a browser")
	idle := fs.Duration("idle", panelDefaultIdle, "stop the panel's background process after this long without a request (1m to 24h)")
	directory := fs.String("directory", "", "private registry directory")
	panelDir := fs.String("panel-directory", "", "private directory for the panel's runtime record and socket")
	refresh := fs.Duration("refresh", dockDefaultRefresh, "how often the page reads again (5s to 10m)")
	staleAfter := fs.Duration("stale-after", defaultStaleAfter, "age at which a check or child listing is shown as stale")
	offline := fs.Bool("offline", false, "read saved evidence without daemon or quota provider queries")
	changes := fs.Bool("allow-changes", false, "offer reviewed changes to accounts, routes and send allowances, provider sign-in and quota reads")
	readOnly := fs.Bool("read-only", false, "open a panel that cannot change anything (pause, stop and resume are offered by default)")
	fs.Bool("studio", false, "open Looptender Studio (the default; kept for older callers)")
	classic := new(bool)
	if name == "panel" {
		fs.BoolVar(classic, "classic", false, "refused: the old panel page is gone")
	}
	studioDir := fs.String("studio-dir", "", "serve this directory's Studio files at studio/ in a panel this command starts")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			usage := panelUsage
			if name == "studio" {
				usage = studioUsage
			}
			fmt.Fprintln(e.stdout, usage)
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		if name != "panel" && strings.Contains(err.Error(), "flag provided but not defined: -classic") {
			e.errf("%s: %s", name, panelClassicGone)
			return exitUsage
		}
		e.errf("%s: invalid arguments; see %s --help", name, name)
		return exitUsage
	}
	inTerminal := !panelSupported()
	if inTerminal {
		refusal := ""
		switch {
		case *classic:
			refusal = studioTerminalNoClassic
		case *changes:
			refusal = studioTerminalNoChanges
		case *panelDir != "":
			refusal = studioTerminalNoPanel
		}
		if refusal != "" {
			e.errf("%s: %s", name, refusal)
			return exitUsage
		}
	}
	if *classic {
		e.errf("%s: %s", name, panelClassicGone)
		return exitUsage
	}
	if *readOnly && *changes {
		e.errf("%s: --read-only and --allow-changes do not go together", name)
		return exitUsage
	}
	want := panelControlsMode
	switch {
	case *readOnly:
		want = panelReadOnly
	case *changes:
		want = panelFullMode
	}
	if *studioDir != "" {
		abs, err := filepath.Abs(*studioDir)
		if st, serr := os.Stat(abs); err != nil || serr != nil || !st.IsDir() {
			e.errf("%s: --studio-dir must name a directory", name)
			return exitUsage
		}
		*studioDir = abs
	}
	if (*work && *loop == "") || (*account != "" && (!panelAccountID.MatchString(*account) || *loop != "")) || fs.NArg() != 0 || *idle < panelMinIdle || *idle > panelMaxIdle || *refresh < dockMinRefresh || *refresh > dockMaxRefresh || *staleAfter <= 0 {
		if name == "panel" {
			e.errf("panel: idle 1m-24h, refresh 5s-10m, a positive stale-after; no positional arguments except status, stop or list")
		} else {
			e.errf("studio: idle 1m-24h, refresh 5s-10m, a positive stale-after; no positional arguments except status, stop, list or remote")
		}
		return exitUsage
	}
	_, err := registryDirectory(*directory)
	if err != nil {
		e.errf("%s: registry directory unavailable", name)
		return exitUsage
	}
	dir := ""
	if !inTerminal {
		if dir, err = panelDirectory(*panelDir); err != nil {
			e.errf("%s: %v", name, err)
			return exitUsage
		}
	}
	if *panelDir == "" && !inTerminal {
		if legacy, running := panelLegacyRunning(); running {
			presence, old := panelFind(e.ctx, legacy)
			if presence != panelRunning || ((old.mode() > panelReadOnly || want > panelReadOnly) && !panelReuseAllowed(old)) {
				e.errf("%s: legacy panel build authority differs or is unknown; explicitly stop the panel before restarting it", name)
				return exitFailed
			}
		}
		if legacy, stopped := panelRetireLegacy(); stopped {
			fmt.Fprintf(e.stdout, "Stopped a panel an earlier build started at %s.\n", legacy)
		}
	}
	key := ""
	if *account != "" {
		key = "a" + panelAccountByIDOrHandle(panelAccountsDir, *account)
	}
	if *loop != "" {
		if key, err = panelLoopKey(*directory, *loop); err != nil {
			e.errf("%s: %v", name, err)
			return exitFailed
		}
	}
	switch {
	case *account != "":
		key = studioOpeningKey(studioAccountsPage + "/" + panelAccountHandle(panelAccountsDir, *account))
	case *work:
		key = studioOpeningKey(studioWorkPage + "/" + key)
	default:
		key = studioOpeningKey(key)
	}
	opts := panelOptions{dir: dir, registry: *directory, idle: *idle, refresh: *refresh, staleAfter: *staleAfter, offline: *offline, changes: want == panelFullMode, controls: want == panelControlsMode, studioDir: *studioDir}
	if inTerminal {
		return studioInTerminal(e, name, opts, key, os.Stdin)
	}
	rec, started, restarted, takeover, err := panelOpenMode(e, opts, want)
	if takeover != nil {
		fmt.Fprintf(e.stdout, "Took over from the panel an agent started at %s: nothing was in flight, so it stopped and this one replaces it; a page open on it ends. Recorded in %s.\n", takeover.Replaced.StartedAt.Local().Format("15:04"), filepath.Join(dir, panelTakeoverName))
	}
	if err != nil {
		e.errf("%s: %v", name, err)
		return exitFailed
	}
	if restarted {
		fmt.Fprintln(e.stdout, "Restarted the running panel so the page can change loops: a page already open on it ends; this one replaces it.")
	}
	var browser func(page string) []string
	why := ""
	if !*noOpen {
		if browser, err = panelBrowser(e.ctx); err != nil {
			why = fmt.Sprintf("No browser was started: %v. ", err)
		}
	}
	opening, fellBack, err := panelOpeningOrStudio(func(k string) (string, error) { return panelRequestOpening(e.ctx, dir, rec, k, browser != nil) }, key)
	if err != nil {
		e.errf("%s: %v", name, err)
		return exitFailed
	}
	switch fellBack {
	case studioOpeningKey(studioAccountsPage):
		fmt.Fprintln(e.stdout, panelEarlierAccountNotice)
	case studioOpenKey:
		fmt.Fprintln(e.stdout, panelEarlierBuildNotice)
	}
	mode := ""
	switch rec.mode() {
	case panelFullMode:
		mode = " Changes are allowed from the page. " + panelFullModeNotice + " " + panelExposure + " looptender panel stop turns them off."
	case panelControlsMode:
		mode = " The page can pause, stop and resume loops, each after a review. " + panelControlsExposure + " looptender panel --read-only opens a panel that cannot."
	}
	if browser == nil {
		fmt.Fprintf(e.stdout, why+"Open this address in a browser on this computer within 30 seconds. It works once:\n\n  %s\n\nAnyone who can read this terminal can use it during those 30 seconds. Run looptender panel again for a new one. looptender panel stop ends the panel's background process; supervision is not affected.%s\n", opening, mode)
		return exitOK
	}
	argv := browser(opening)
	cmd := exec.Command(argv[0], argv[1:]...)
	if err := cmd.Start(); err != nil {
		e.errf("%s: could not start a browser. Run looptender %s --no-open and open the address it prints.", name, name)
		return exitFailed
	}
	go func() { _ = cmd.Wait() }()
	what := "Opened the looptender panel in your browser."
	if started {
		what = "Started the looptender panel and opened it in your browser."
	}
	fmt.Fprintf(e.stdout, "%s It stops by itself %s after the last page stops reading from it; supervision is not affected.%s\n", what, time.Duration(rec.IdleSeconds)*time.Second, mode)
	return exitOK
}

type panelStatus struct {
	SchemaVersion         int        `json:"schemaVersion"`
	Running               bool       `json:"running"`
	Answering             bool       `json:"answering"`
	StartedAt             *time.Time `json:"startedAt,omitempty"`
	Port                  int        `json:"port,omitempty"`
	IdleSeconds           int        `json:"idleSeconds,omitempty"`
	IdleRemainingSeconds  *int       `json:"idleRemainingSeconds,omitempty"`
	InUse                 bool       `json:"inUse"`
	ChangesAllowed        bool       `json:"changesAllowed"`
	ChangesAllowedSeconds *int       `json:"changesAllowedSeconds,omitempty"`
	Mode                  string     `json:"mode,omitempty"`
	EarlierBuildPanel     string     `json:"earlierBuildPanel,omitempty"`
	Exposure              string     `json:"exposure"`
}

func panelStatusCommand(e env, args []string) int {
	if !panelSupported() {
		e.errf("panel status: %s", studioTerminalNoProcess)
		return exitFailed
	}
	fs := flag.NewFlagSet("panel status", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "print JSON")
	panelDir := fs.String("panel-directory", "", "private directory for the panel's runtime record and socket")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		e.errf("panel status: invalid arguments; usage: looptender panel status [--json]")
		return exitUsage
	}
	dir, err := panelDirectory(*panelDir)
	if err != nil {
		e.errf("panel status: %v", err)
		return exitUsage
	}
	st := panelStatus{SchemaVersion: 1, Exposure: panelExposure}
	if *panelDir == "" {
		if legacy, running := panelLegacyRunning(); running {
			st.EarlierBuildPanel = legacy
		}
	}
	if panelServerHeld(dir) {
		st.Running = true
		if reply, err := panelControl(e.ctx, dir, panelRequest{Op: "status"}); err == nil && reply.Record != nil && validPanelRecord(*reply.Record) {
			started, remaining := reply.Record.StartedAt.UTC(), reply.IdleRemainingSeconds
			st.Answering, st.StartedAt, st.Port, st.IdleSeconds, st.IdleRemainingSeconds = true, &started, reply.Record.Port, reply.Record.IdleSeconds, &remaining
			st.InUse = reply.SinceUseSeconds < 60
			st.Mode = []string{"read_only", "controls", "all"}[reply.Record.mode()]
			if reply.Record.mode() > panelReadOnly {
				allowed := max(0, int(time.Since(started)/time.Second))
				st.ChangesAllowed, st.ChangesAllowedSeconds = true, &allowed
			}
		}
	}
	if *asJSON {
		_ = json.NewEncoder(e.stdout).Encode(st)
		return exitOK
	}
	if st.EarlierBuildPanel != "" {
		fmt.Fprintf(e.stdout, panelLegacyNotice+"\n", st.EarlierBuildPanel)
	}
	switch {
	case !st.Running:
		fmt.Fprintln(e.stdout, "The looptender panel is not running. Run looptender panel to start and open it.")
	case !st.Answering:
		fmt.Fprintln(e.stdout, "The looptender panel is running but not answering. It may be starting or stopping; if this does not change, it is stuck, and ending its process is the way out. Supervision is not affected.")
	default:
		fmt.Fprintf(e.stdout, "The looptender panel is running on this computer only, port %d, since %s.\n", st.Port, st.StartedAt.Local().Format("2006-01-02 15:04 MST"))
		idle := time.Duration(st.IdleSeconds) * time.Second
		if st.InUse {
			fmt.Fprintf(e.stdout, "In use: a page read from it in the last minute. It stops by itself %s after the last page stops reading; a page left open and visible keeps it running.\n", idle)
		} else {
			fmt.Fprintf(e.stdout, "It stops by itself after %s without a page reading from it: in about %s if nothing does.\n", idle, (time.Duration(*st.IdleRemainingSeconds) * time.Second).Round(time.Minute))
		}
		switch {
		case st.Mode == "all":
			fmt.Fprintf(e.stdout, "Changes allowed for %s. %s %s looptender panel stop turns them off.\n", dockSpan(time.Duration(*st.ChangesAllowedSeconds)*time.Second), panelFullModeNotice, panelExposure)
		case st.ChangesAllowed:
			fmt.Fprintf(e.stdout, "Pause, stop and resume allowed for %s, each after a review. %s\n", dockSpan(time.Duration(*st.ChangesAllowedSeconds)*time.Second), panelControlsExposure)
		default:
			fmt.Fprintln(e.stdout, "Read-only: started with --read-only.")
		}
		fmt.Fprintln(e.stdout, "looptender panel opens it; looptender panel stop ends it. Supervision is not affected either way.")
	}
	return exitOK
}

func panelStopCommand(e env, args []string) int {
	if !panelSupported() {
		e.errf("panel stop: %s", studioTerminalNoProcess)
		return exitFailed
	}
	fs := flag.NewFlagSet("panel stop", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	panelDir := fs.String("panel-directory", "", "private directory for the panel's runtime record and socket")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		e.errf("panel stop: invalid arguments; usage: looptender panel stop")
		return exitUsage
	}
	dir, err := panelDirectory(*panelDir)
	if err != nil {
		e.errf("panel stop: %v", err)
		return exitUsage
	}
	if *panelDir == "" {
		if legacy, stopped := panelRetireLegacy(); stopped {
			fmt.Fprintf(e.stdout, "Stopped a panel an earlier build started at %s.\n", legacy)
		}
	}
	other := ""
	if *panelDir == "" {
		other = panelServerUnderOtherName(dir)
	}
	wasRunning, err := panelStopAt(e, dir)
	if err != nil {
		e.errf("panel stop: %v", err)
		return exitFailed
	}
	if other != "" {
		also, err := panelStopAt(e, other)
		if err != nil {
			e.errf("panel stop: the panel running at %s: %v", other, err)
			return exitFailed
		}
		if also {
			fmt.Fprintf(e.stdout, "Stopped a second panel, running at %s.\n", other)
		}
		wasRunning = wasRunning || also
	}
	if !wasRunning {
		fmt.Fprintln(e.stdout, "The looptender panel is not running.")
		return exitOK
	}
	fmt.Fprintln(e.stdout, "Stopped the looptender panel. Supervision is not affected.")
	return exitOK
}

func panelStopAt(e env, dir string) (bool, error) {
	lk, err := acquirePanelOpenLock(e.ctx, dir)
	if err != nil {
		return false, err
	}
	defer lk.Release()
	presence, _ := panelFind(e.ctx, dir)
	if presence == panelAbsent {
		panelRemoveLeftovers(dir)
		return false, nil
	}
	if _, err := panelControl(e.ctx, dir, panelRequest{Op: "stop"}); err != nil {
		return true, errors.New(panelNotAnsweringText)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if !panelServerHeld(dir) {
			return true, nil
		}
	}
	return true, errors.New("the panel was asked to stop and has not finished")
}

type panelList struct {
	AccountQuotas     *panelQuotaList         `json:"accountQuotas,omitempty"`
	AccountUse        []accountuse.AccountUse `json:"accountUse,omitempty"`
	UsageLimitWords   *usageLimitWords        `json:"usageLimitWords,omitempty"`
	SchemaVersion     int                     `json:"schemaVersion"`
	Device            string                  `json:"device,omitempty"`
	ReadAt            time.Time               `json:"readAt"`
	Registry          string                  `json:"registry"`
	Complete          bool                    `json:"complete"`
	AllClear          bool                    `json:"allClear"`
	NeedsYou          int                     `json:"needsYou"`
	Unread            int                     `json:"unread"`
	Omitted           int                     `json:"omitted"`
	Loops             []panelListLoop         `json:"loops"`
	Archived          int                     `json:"archived"`
	Inactive          int                     `json:"inactive,omitempty"`
	Volumes           []dockVolume            `json:"volumes,omitempty"`
	Host              *hostStatus             `json:"host,omitempty"`
	Notices           []panelNotice           `json:"notices"`
	Notify            *notifyState            `json:"notify,omitempty"`
	CanAll            []string                `json:"canAll"`
	InstalledBuild    string                  `json:"installedBuild,omitempty"`
	BuildFreshness    *buildFreshnessSummary  `json:"buildFreshness,omitempty"`
	EarlierBuildPanel string                  `json:"earlierBuildPanel,omitempty"`
}

type panelWaiting struct {
	Kind    string     `json:"kind"`
	By      string     `json:"by"`
	Since   *time.Time `json:"since,omitempty"`
	AtLeast bool       `json:"atLeast,omitempty"`
}

type panelListLoop struct {
	ActivityAt     *time.Time        `json:"activityAt,omitempty"`
	Key            string            `json:"key"`
	DiskSpace      string            `json:"diskSpace,omitempty"`
	Name           string            `json:"name"`
	State          string            `json:"state"`
	Phrase         string            `json:"phrase"`
	NeedsYou       bool              `json:"needsYou"`
	Reason         string            `json:"reason"`
	Waiting        *panelWaiting     `json:"waiting,omitempty"`
	CheckedAt      *time.Time        `json:"checkedAt,omitempty"`
	Supervisor     string            `json:"supervisor"`
	UsageLimit     *usageLimitStatus `json:"usageLimit,omitempty"`
	NoProgress     string            `json:"noProgress,omitempty"`
	UsageBurn      string            `json:"usageBurn,omitempty"`
	Can            []string          `json:"can"`
	Observed       bool              `json:"observed,omitempty"`
	ObservedWakes  bool              `json:"observedWakes,omitempty"`
	ObservedNote   string            `json:"observedNote,omitempty"`
	OverdueSince   *time.Time        `json:"overdueSince,omitempty"`
	RecordedBuild  string            `json:"recordedBuild,omitempty"`
	BuildDiffers   bool              `json:"buildDiffers,omitempty"`
	BuildFreshness *buildFreshness   `json:"buildFreshness,omitempty"`
	Provider       string            `json:"provider,omitempty"`
	Model          string            `json:"model,omitempty"`
	Moved          *clientMoved      `json:"moved,omitempty"`
	Archived       *archiveView      `json:"archived,omitempty"`
	ArchiveLapsed  *archiveView      `json:"archiveLapsed,omitempty"`
	Inactive       bool              `json:"inactive,omitempty"`
	Naming         *loopNaming       `json:"naming,omitempty"`
	Lineage        *listLineage      `json:"lineage,omitempty"`
	Superseded     bool              `json:"superseded,omitempty"`
	LanesRunning   int               `json:"lanesRunning,omitempty"`
}

func buildPanelList(r dockReport) panelList {
	out := panelList{SchemaVersion: 1, ReadAt: r.ReadAt, Registry: r.Registry.Availability, Complete: r.Complete, AllClear: r.AllClear,
		NeedsYou: len(r.NeedsYou), Unread: r.Unread, Omitted: r.Registry.Omitted, Loops: []panelListLoop{}}
	out.AccountQuotas = panelQuotaSummary(r)
	out.AccountUse = r.AccountUse
	out.Volumes = r.Volumes
	out.Notices = r.Notices
	out.Notify = r.Notify
	out.Host = r.Host
	if out.Notices == nil {
		out.Notices = []panelNotice{}
	}
	out.InstalledBuild = shortBuildLabel(version)
	out.BuildFreshness = r.BuildFreshness
	needs := map[string]bool{}
	overdue := map[string]*time.Time{}
	for _, n := range r.NeedsYou {
		needs[n.Key] = true
		if n.Kind == "overdue" && n.Since != nil {
			overdue[n.Key] = n.Since
		}
	}
	out.CanAll = []string{}
	for _, l := range r.Loops {
		for _, a := range []string{"pause", "stop"} {
			if slices.Contains(l.Can, a) && !slices.Contains(out.CanAll, a) {
				out.CanAll = append(out.CanAll, a)
			}
		}
		row := panelListLoop{Key: l.Key, Name: l.Name, DiskSpace: dockDiskLevel(l.DiskSpace), State: l.State, Phrase: l.Phrase, NeedsYou: needs[l.Key], Can: l.Can, Observed: l.Observed, ObservedWakes: l.ObservedWakes, ObservedNote: l.ObservedNote, OverdueSince: overdue[l.Key], Provider: l.Provider, Model: l.Model, Moved: l.Moved,
			BuildDiffers: l.Build.Availability == "different", BuildFreshness: l.BuildFreshness.public()}
		var inst string
		row.RecordedBuild, inst = shortBuildPair(l.Build.Recorded, version)
		if len(inst) > len(out.InstalledBuild) {
			out.InstalledBuild = inst
		}
		if np := l.NoProgress; np != nil && np.Availability == "flagged" {
			row.NoProgress = np.Text
		}
		if u := l.UsageBurn; u != nil {
			row.UsageBurn = u.Words
		}
		row.Reason, row.CheckedAt, row.Supervisor = l.Detail, l.LastCheck.At, l.Supervisor
		row.ActivityAt = l.ActivityAt
		row.LanesRunning = l.LanesRunning
		row.UsageLimit = l.UsageLimit.compact()
		if row.UsageLimit != nil && out.UsageLimitWords == nil {
			out.UsageLimitWords = usageLimitGlossary()
		}
		if w := l.Waiting; w != nil {
			row.Reason = w.Reason
			row.Waiting = &panelWaiting{Kind: w.Kind, By: w.By, Since: w.Since, AtLeast: w.SinceEvidence == "control_changed"}
		}
		if l.State == "waiting_on_limit" && r.Accounts != nil {
			if text := observedLimitReason(l.RouteAccount, l.UsageLimit, r.Accounts.Cards, r.ReadAt); text != "" {
				row.Reason = text
			}
		}
		row.Archived, row.ArchiveLapsed, row.Inactive = withoutNote(l.Archived), withoutNote(l.ArchiveLapsed), l.Inactive
		row.Naming, row.Lineage = l.Naming, l.Lineage
		row.Superseded = l.Hold.State == "superseded" || (l.Archived != nil && l.Archived.ContinuedIn != nil)
		if row.Archived != nil {
			out.Archived++
		} else if row.Inactive {
			out.Inactive++
		}
		out.Loops = append(out.Loops, row)
	}
	return out
}

func panelListCommand(e env, args []string) int {
	fs := flag.NewFlagSet("panel list", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "print JSON")
	directory := fs.String("directory", "", "private registry directory")
	staleAfter := fs.Duration("stale-after", defaultStaleAfter, "age at which a check is shown as stale")
	offline := fs.Bool("offline", false, "read saved evidence without daemon or quota provider queries")
	client := fs.String("client", "", "the calling program's NAME@VERSION (bb-plugin, macos-menu), recorded for looptender build list in a panel directory that already exists")
	archived := fs.Bool("archived", false, "text: list the archived loops instead of the others (JSON always has every loop)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *staleAfter <= 0 {
		e.errf("panel list: invalid arguments; usage: looptender panel list [--json] [--archived] [--directory private-registry] [--client NAME@VERSION]")
		return exitUsage
	}
	defer noteClient(*client, "")
	if _, err := registryDirectory(*directory); err != nil {
		e.errf("panel list: registry directory unavailable")
		return exitUsage
	}
	reader := &dockReader{ctx: e.ctx, directory: *directory, refresh: dockDefaultRefresh, staleAfter: *staleAfter, query: inspectDaemon, accountsDir: panelAccountsDir, routerOffline: *offline}
	if *offline {
		reader.query = func(ctx context.Context, dir, current string, _ bool) daemonStatus {
			return inspectDaemon(ctx, dir, current, true)
		}
	}
	ctx, cancel := context.WithTimeout(e.ctx, dockReadTimeout)
	defer cancel()
	list := buildPanelList(reader.read(ctx, false))
	list.Device = reader.hostname()
	if legacy, running := panelLegacyRunning(); running {
		list.EarlierBuildPanel = legacy
	}
	if e.ctx.Err() != nil {
		e.errf("panel list: cancelled")
		return exitFailed
	}
	if *asJSON {
		if err := json.NewEncoder(e.stdout).Encode(list); err != nil {
			return exitFailed
		}
	} else {
		w := bufio.NewWriter(e.stdout)
		if len(list.Loops) > 0 {
			printDevice(w, "Loops on %s:\n", list.Device)
		}
		switch {
		case list.Registry != "available":
			fmt.Fprintln(w, "The registry could not be read.")
		case len(list.Loops) == 0:
			fmt.Fprintln(w, "No loops are registered. Register one with looptender registry add.")
		}
		for _, l := range list.Loops {
			if (l.Archived != nil) != *archived {
				continue
			}
			if l.Archived != nil {
				fmt.Fprintf(w, "%s: archived %s\n", listNameLine(l.Name, l.Naming), archiveSince(l.Archived))
				continue
			}
			fmt.Fprintf(w, "%s: %s\n", listNameLine(l.Name, l.Naming), l.Phrase)
		}
		switch {
		case *archived && list.Archived == 0:
			fmt.Fprintln(w, "No loop is archived.")
		case !*archived && list.Archived > 0:
			fmt.Fprintf(w, "%s archived, not shown: looptender panel list --archived lists %s.\n", dockPlural(list.Archived, "loop", "loops"), plural(list.Archived, "it", "them"))
		}
		switch {
		case list.NeedsYou == 1:
			fmt.Fprintln(w, "1 loop needs you or could not be read. Run looptender panel to see why.")
		case list.NeedsYou > 1:
			fmt.Fprintf(w, "%d loops need you or could not be read. Run looptender panel to see why.\n", list.NeedsYou)
		case list.AllClear:
			fmt.Fprintln(w, "Nothing needs you.")
		case list.Registry == "available":
			fmt.Fprintln(w, "Not every loop was read, so this cannot say that nothing needs you.")
		}
		if list.EarlierBuildPanel != "" {
			fmt.Fprintf(w, panelLegacyNotice+"\n", list.EarlierBuildPanel)
		}
		_ = w.Flush()
	}
	if list.Registry != "available" {
		return exitFailed
	}
	return exitOK
}

func panelCallerKind() string {
	if os.Getenv("BB_THREAD_ID") != "" || os.Getenv(control.SupervisedLoopVar) != "" {
		return "agent"
	}
	return "person"
}

func panelReuseAllowed(rec panelRecord) bool {
	if rec.mode() == panelReadOnly {
		return true
	}
	return rec.BuildAuthority == panelCallerKind() && rec.Caller == panelCallerHash()
}

func panelOpenMode(e env, o panelOptions, want int) (panelRecord, bool, bool, *panelTakeoverRecord, error) {
	lk, err := acquirePanelOpenLock(e.ctx, o.dir)
	if err != nil {
		return panelRecord{}, false, false, nil, err
	}
	rec, started, err := panelEnsure(e.ctx, o)
	_ = lk.Release()
	if err != nil || started {
		return rec, started, false, nil, err
	}
	if reg, _ := registryDirectory(o.registry); panelMayTakeOver(rec, panelCallerKind()) && (rec.Registry == reg || panelSameDefaultRegistry(rec.Registry, reg)) {
		t, err := panelTakeOverAt(e, o.dir)
		if err != nil {
			return rec, false, false, nil, fmt.Errorf("caller authority differs: a panel an agent started is running and was not taken over: %v", err)
		}
		if lk, err = acquirePanelOpenLock(e.ctx, o.dir); err != nil {
			return panelRecord{}, false, false, &t, err
		}
		defer lk.Release()
		rec, started, err = panelEnsure(e.ctx, o)
		if err == nil && !started && rec.mode() > panelReadOnly && !panelReuseAllowed(rec) {
			err = errors.New("caller authority differs: another panel started in the meantime; run looptender panel stop first")
		}
		return rec, started, false, &t, err
	}
	rec2, started, restarted, err := panelOpenModeAfter(e, o, want, rec)
	return rec2, started, restarted, nil, err
}

func panelOpenModeAfter(e env, o panelOptions, want int, rec panelRecord) (panelRecord, bool, bool, error) {
	var started bool
	if reg, _ := registryDirectory(o.registry); rec.Registry != reg && !panelSameDefaultRegistry(rec.Registry, reg) {
		return rec, false, false, errors.New("a panel for another registry is already running; run looptender panel stop first")
	}
	have := rec.mode()
	switch {
	case want == panelReadOnly && have > panelReadOnly:
		return rec, false, false, errors.New("the running panel can change loops; run looptender panel stop first to open a read-only one, or looptender panel to open it as it is")
	case have > panelReadOnly && !panelReuseAllowed(rec):
		return rec, false, false, errors.New("caller authority differs: a panel that can change loops is running for another conversation or a person; it is not opened from here. Run looptender panel stop first, or open it as whoever started it")
	case have >= want:
		return rec, false, false, nil
	}
	if _, err := panelStopAt(e, o.dir); err != nil {
		return panelRecord{}, false, false, err
	}
	lk, err := acquirePanelOpenLock(e.ctx, o.dir)
	if err != nil {
		return panelRecord{}, false, false, err
	}
	defer lk.Release()
	rec, started, err = panelEnsure(e.ctx, o)
	return rec, started, err == nil, err
}

func panelBuildReuseAllowed(rec panelRecord, caller string) bool {
	return (caller == "person" || caller == "agent") && rec.BuildAuthority == caller
}

func dockDiskLevel(d *dockDiskSpace) string {
	if d == nil {
		return ""
	}
	return d.Level
}
