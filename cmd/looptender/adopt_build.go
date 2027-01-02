package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/diskspace"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
)

const (
	adoptCommandName = "__adopt-build"
	adoptProtocol    = 1
	adoptStateFormat = 19
	adoptRecordName  = "build-adoption.json"
	adoptProbeLimit  = 10 * time.Second
	adoptCheckLimit  = 60 * time.Second
	adoptImageLimit  = 256 << 20
)

const (
	adoptSwitching = "switching"
	adoptAdopted   = "adopted"
	adoptRefused   = "refused"
	adoptReturned  = "returned"
	adoptFailed    = "failed"
	adoptHandedOff = "handed_off"
)

type adoptBuildID struct {
	Label  string `json:"label,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}

type adoptRecord struct {
	Version int          `json:"version"`
	Outcome string       `json:"outcome"`
	At      time.Time    `json:"at"`
	Mode    string       `json:"mode,omitempty"`
	From    adoptBuildID `json:"from"`
	To      adoptBuildID `json:"to"`
	Reason  string       `json:"reason,omitempty"`
}

func loadAdoptRecord(dir string) (*adoptRecord, error) {
	b, err := snapshot.ReadFile(filepath.Join(dir, adoptRecordName))
	if err != nil {
		return nil, err
	}
	var r adoptRecord
	if err := json.Unmarshal(b, &r); err != nil || r.Version != 1 {
		return nil, errors.New("build adoption record unreadable")
	}
	return &r, nil
}

func saveAdoptRecord(dir string, r adoptRecord) error {
	r.Version = 1
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".build-adoption-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Chmod(0o600)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return snapshot.Replace(f.Name(), filepath.Join(dir, adoptRecordName))
}

type adoptProbe struct {
	Protocol    int    `json:"protocol"`
	StateFormat int    `json:"stateFormat"`
	Version     string `json:"version"`
	ConfigArg   bool   `json:"configArg,omitempty"`
}

type adoptCandidate struct {
	path     string
	file     *os.File
	identity state.FileIdentity
	sha      string
	viaLink  bool
	dirs     []string
}

func (c *adoptCandidate) close() {
	if c != nil && c.file != nil {
		c.file.Close()
	}
}

type buildAdopter struct {
	launch           string
	from             string
	loop             string
	disk, diskSeed   *diskWatch
	image            *state.ExecutableImage
	cfgPath          string
	stateDir         string
	mode             string
	expectedStateDir string
	daemonLock       *lock.Lock
	off              string
	skip, noted      map[string]bool
	known            map[state.FileIdentity]string
	run              func(ctx context.Context, c *adoptCandidate, args ...string) ([]byte, int, error)
	jsonChecks       bool
	exec             func(c *adoptCandidate, argv []string, env []string, keep []*os.File) error
	dirs             func(dirs []string) string
	ready            func(lease *ownerLease) string
	monitor          *daemoninfo.Server
	lastMoment       func()
	now              func() time.Time
}

func newBuildAdopter(cfgPath, stateDir, mode, expectedStateDir string, daemonLock *lock.Lock) *buildAdopter {
	a := &buildAdopter{cfgPath: cfgPath, stateDir: stateDir, mode: mode, expectedStateDir: expectedStateDir, daemonLock: daemonLock, image: processExecutableImage,
		skip: map[string]bool{}, noted: map[string]bool{}, known: map[state.FileIdentity]string{}, run: runAdoptCommand, exec: execAdoptCandidate, dirs: adoptDirsRefusal, now: time.Now}
	a.ready = a.loopReady
	if len(os.Args) > 0 {
		a.launch = os.Args[0]
	}
	switch {
	case !adoptSupported:
		a.off = "not available on this platform"
	case !filepath.IsAbs(a.launch):
		a.off = "the daemon was not started by an absolute path"
	case a.image == nil:
		a.off = "the running build's file could not be identified"
	case daemonLock == nil:
		a.off = "the daemon lock cannot be handed on"
	}
	if a.off == "" {
		from, err := filepath.EvalSymlinks(a.image.Path)
		info, serr := os.Stat(from)
		if id, ok := state.IdentityOf(info); err != nil || serr != nil || !ok || id != a.image.Identity {
			a.off = "the running build's file has already been replaced; restart supervision to use the installed one"
		} else {
			a.from = from
		}
	}
	if r, err := loadAdoptRecord(stateDir); err == nil {
		switch r.Outcome {
		case adoptReturned:
			if r.From.SHA256 != "" {
				a.skip[r.From.SHA256] = true
			}
		case adoptRefused, adoptFailed:
			if r.To.SHA256 != "" {
				a.skip[r.To.SHA256] = true
			}
		}
	}
	return a
}

func runAdoptCommand(ctx context.Context, c *adoptCandidate, args ...string) ([]byte, int, error) {
	cmd := adoptCommand(ctx, c, args...)
	cmd.Env = adoptCommandEnv(os.Environ())
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return out, -1, ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return out, exit.ExitCode(), nil
	}
	if err != nil {
		return out, -1, err
	}
	return out, 0, nil
}

func adoptCommandEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if !strings.HasPrefix(kv, "BB_THREAD_ID=") {
			out = append(out, kv)
		}
	}
	return out
}

func resolveLaunch(p string) (target string, dirs []string, viaLink bool, err error) {
	if !filepath.IsAbs(p) {
		return "", nil, false, errors.New("not absolute")
	}
	p = filepath.Clean(p)
	for hops := 0; hops < 255; hops++ {
		parts := strings.Split(strings.TrimPrefix(p, string(filepath.Separator)), string(filepath.Separator))
		cur, linked := string(filepath.Separator), false
		for i, part := range parts {
			next := filepath.Join(cur, part)
			info, err := os.Lstat(next)
			if err != nil {
				return "", nil, false, err
			}
			if info.Mode()&os.ModeSymlink == 0 {
				cur = next
				continue
			}
			link, err := os.Readlink(next)
			if err != nil {
				return "", nil, false, err
			}
			if !filepath.IsAbs(link) {
				link = filepath.Join(cur, link)
			}
			dirs = append(dirs, cur)
			p, viaLink, linked = filepath.Join(append([]string{link}, parts[i+1:]...)...), true, true
			break
		}
		if !linked {
			return p, append(dirs, filepath.Dir(p)), viaLink, nil
		}
	}
	return "", nil, false, errors.New("too many links")
}

func (a *buildAdopter) candidate() *adoptCandidate {
	target, dirs, _, err := resolveLaunch(a.launch)
	if err != nil {
		return nil
	}
	f, err := os.Open(target)
	if err != nil {
		return nil
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > adoptImageLimit {
		f.Close()
		return nil
	}
	id, ok := state.IdentityOf(info)
	if !ok || id == a.image.Identity {
		f.Close()
		return nil
	}
	sha, ok := a.known[id]
	if !ok {
		if sha, err = adoptDigestFile(f); err != nil {
			f.Close()
			return nil
		}
		a.known = map[state.FileIdentity]string{id: sha}
	}
	if sha == a.image.Digest() {
		f.Close()
		return nil
	}
	return &adoptCandidate{path: target, file: f, identity: id, sha: sha, viaLink: target != a.from, dirs: dirs}
}

func adoptDigestFile(f *os.File) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(f, 0, adoptImageLimit+1)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (a *buildAdopter) verify(c *adoptCandidate) bool {
	info, err := c.file.Stat()
	if err != nil {
		return false
	}
	if id, ok := state.IdentityOf(info); !ok || id != c.identity {
		return false
	}
	if sha, err := adoptDigestFile(c.file); err != nil || sha != c.sha {
		return false
	}
	target, _, _, err := resolveLaunch(a.launch)
	if err != nil || target != c.path {
		return false
	}
	named, err := os.Stat(target)
	return err == nil && os.SameFile(info, named)
}

func shortDigest(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func (a *buildAdopter) loopReady(lease *ownerLease) string {
	fresh, err := config.Load(a.cfgPath)
	switch {
	case err != nil:
		return "the configuration does not load"
	case fresh.Loop.StateDir != a.stateDir:
		return adoptStateDirReason
	case checkTransferSources(fresh, false) != nil:
		return "a transfer of the loop is pending"
	case checkOwnership(a.stateDir, lease) != nil:
		return "the loop's owner changed"
	}
	if _, archived := archivedNow(a.stateDir); archived {
		return "the loop is archived"
	}
	return ""
}

const adoptStateDirReason = "the configuration names another state_dir; restart the daemon deliberately to apply it, and the installed build with it"

var errAdoptChanged = errors.New("changed since it was checked")

type adoptPayload struct {
	Config                  string       `json:"config"`
	Loop                    string       `json:"loop,omitempty"`
	StateDir                string       `json:"stateDir"`
	Mode                    string       `json:"mode"`
	LockFD                  uint64       `json:"lockFd"`
	From                    string       `json:"from"`
	FromSHA                 string       `json:"fromSha"`
	FromLabel               string       `json:"fromLabel"`
	ExpectSHA               string       `json:"expectSha"`
	OwnerThread             string       `json:"ownerThread"`
	OwnerGeneration         uint64       `json:"ownerGeneration"`
	ExpectedStateDir        string       `json:"expectedStateDir,omitempty"`
	DiskEpisode             *diskEpisode `json:"diskEpisode,omitempty"`
	Returning               string       `json:"returning,omitempty"`
	DaemonStartedAt         *time.Time   `json:"daemonStartedAt,omitempty"`
	DaemonLastPassStartedAt *time.Time   `json:"daemonLastPassStartedAt,omitempty"`
	DaemonLastPassAt        *time.Time   `json:"daemonLastPassAt,omitempty"`
	ConfigArg               bool         `json:"configArg,omitempty"`
	JSONChecks              bool         `json:"jsonChecks,omitempty"`
}

const adoptPayloadLimit = 32 << 10

func handover(p adoptPayload, argv0 string, withConfig bool, run func(argv []string, keep []*os.File) error) error {
	b, err := json.Marshal(p)
	if err != nil || len(b) > adoptPayloadLimit {
		return errors.New("handover too large")
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	_, err = w.Write(b)
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	fd, err := keepFDAcrossExec(r)
	if err != nil {
		return err
	}
	argv := []string{argv0, adoptCommandName, "--handover-fd", strconv.FormatUint(uint64(fd), 10)}
	if withConfig {
		argv = append(argv, "-c", p.Config)
	}
	return run(argv, []*os.File{r})
}

func (a *buildAdopter) atSafePoint(ctx context.Context, cfg *config.Config, lease *ownerLease) {
	setting := cfg.Loop.Daemon.AdoptInstalledBuild
	if a == nil || a.off != "" || ctx.Err() != nil || (setting != nil && !*setting) {
		return
	}
	a.loop = cfg.Loop.Name
	c := a.candidate()
	if c == nil {
		return
	}
	defer c.close()
	if a.skip[c.sha] {
		return
	}
	from := adoptBuildID{Label: version, SHA256: a.image.Digest()}
	to := adoptBuildID{SHA256: c.sha}
	if diskspace.Of(a.stateDir).Level() == diskspace.Critical {
		if !a.noted[c.sha+adoptDiskReason] {
			a.noted[c.sha+adoptDiskReason] = true
			a.note(adoptRecord{Outcome: adoptRefused, Mode: a.mode, From: from, To: to, Reason: adoptDiskReason})
		}
		return
	}
	if setting == nil && !c.viaLink {
		if !a.noted[c.sha] {
			a.noted[c.sha] = true
			a.note(adoptRecord{Outcome: adoptRefused, Mode: a.mode, From: from, To: to, Reason: adoptInPlaceReason})
		}
		return
	}
	refuse := func(reason string) {
		a.skip[c.sha] = true
		a.note(adoptRecord{Outcome: adoptRefused, Mode: a.mode, From: from, To: to, Reason: reason})
	}
	if reason := a.ready(lease); reason != "" {
		if reason == adoptStateDirReason && !a.noted[c.sha+reason] {
			a.noted[c.sha+reason] = true
			a.note(adoptRecord{Outcome: adoptRefused, Mode: a.mode, From: from, To: to, Reason: reason})
		}
		return
	}
	if reason := adoptRunnable(); reason != "" {
		refuse(reason)
		return
	}
	if reason := adoptFileRefusal(c.file); reason != "" {
		refuse(reason)
		return
	}
	if reason := a.dirs(c.dirs); reason != "" {
		refuse(reason)
		return
	}
	pctx, cancel := context.WithTimeout(ctx, adoptProbeLimit)
	out, code, err := a.run(pctx, c, adoptCommandName, "--probe")
	cancel()
	if ctx.Err() != nil {
		return
	}
	var probe adoptProbe
	if err != nil || code != 0 || json.Unmarshal(out, &probe) != nil || probe.Protocol != adoptProtocol {
		refuse(adoptTakeOverReason)
		return
	}
	to.Label = dockBuildLabel(probe.Version)
	if probe.StateFormat < adoptStateFormat {
		refuse(adoptStateFormatReason)
		return
	}
	vctx, cancel := context.WithTimeout(ctx, adoptCheckLimit)
	_, code, err = a.run(vctx, c, "validate", "-c", a.cfgPath)
	cancel()
	if ctx.Err() != nil {
		return
	}
	if err != nil || code != 0 {
		refuse(adoptValidateReason)
		return
	}
	tick, err := lock.Acquire(a.stateDir)
	if err != nil {
		return
	}
	defer tick.Release()
	if !a.verify(c) || a.ready(lease) != "" {
		return
	}
	fd, restore, err := a.daemonLock.KeepAcrossExec()
	if err != nil {
		refuse("the daemon lock cannot be handed on")
		return
	}
	defer restore()
	thread, generation := "", uint64(0)
	if lease != nil {
		thread, generation = lease.thread, lease.generation
	}
	payload := adoptPayload{Config: a.cfgPath, Loop: a.loop, StateDir: a.stateDir, Mode: a.mode, LockFD: uint64(fd), From: a.from, FromSHA: from.SHA256, FromLabel: from.Label,
		ExpectSHA: c.sha, OwnerThread: thread, OwnerGeneration: generation, ExpectedStateDir: a.expectedStateDir, ConfigArg: adoptConfigArg(), JSONChecks: a.jsonChecks}
	if adoptConfigArg() {
		payload.DaemonStartedAt, payload.DaemonLastPassStartedAt, payload.DaemonLastPassAt = optionalTime(a.monitor.StartedAt()), optionalTime(a.monitor.LastPassStartedAt()), optionalTime(a.monitor.LastPassAt())
		payload.DiskEpisode = a.disk.episode()
	}
	a.note(adoptRecord{Outcome: adoptSwitching, Mode: a.mode, From: from, To: to})
	err = handover(payload, a.launch, probe.ConfigArg && adoptConfigArg(), func(argv []string, keep []*os.File) error {
		if a.lastMoment != nil {
			a.lastMoment()
		}
		if !a.verify(c) {
			return errAdoptChanged
		}
		return a.exec(c, argv, environBeforeSelfMark(os.Environ()), keep)
	})
	if errors.Is(err, errAdoptChanged) {
		a.note(adoptRecord{Outcome: adoptRefused, Mode: a.mode, From: from, To: to, Reason: adoptChangedReason})
		return
	}
	a.skip[c.sha] = true
	a.note(adoptRecord{Outcome: adoptRefused, Mode: a.mode, From: from, To: to, Reason: adoptStartReason})
}

const (
	adoptTakeOverReason    = "the installed build cannot take over a running daemon; restart supervision to use it"
	adoptStateFormatReason = "the installed build is older than this loop's state format; going back needs the documented stop, restore and start"
	adoptValidateReason    = "the installed build does not validate this loop's configuration"
	adoptChangedReason     = "the installed build changed just before the switch; it is checked again after the next check"
	adoptStartReason       = "the installed build could not be started; this daemon carries on with its build"
)

const adoptDiskReason = "waiting for room: the volume that holds the state directory is nearly full (below 100 MiB free); the switch is tried again after each check"

const adoptInPlaceReason = "a different build is at the launch path, written over the old file rather than installed by moving a link; restart supervision to use it, or set loop.daemon.adopt_installed_build: true to adopt such builds"

func (a *buildAdopter) note(r adoptRecord) {
	r.At = a.now().UTC()
	noteAdoption(a.stateDir, a.loop, r)
}

func noteAdoption(dir, loop string, r adoptRecord) {
	if r.At.IsZero() {
		r.At = time.Now().UTC()
	}
	_ = saveAdoptRecord(dir, r)
	extra := map[string]any{"from": shortDigest(r.From.SHA256), "to": shortDigest(r.To.SHA256)}
	if r.Mode != "" {
		extra["mode"] = r.Mode
	}
	_ = state.Append(dir, state.Event{At: r.At, Loop: loop, Event: "daemon", Reason: "build_" + r.Outcome, Error: r.Reason, Extra: extra})
}

func adoptBuildCommand(e env, args []string) int {
	if len(args) == 1 && args[0] == "--probe" {
		_ = json.NewEncoder(e.stdout).Encode(adoptProbe{Protocol: adoptProtocol, StateFormat: adoptStateFormat, Version: version, ConfigArg: adoptConfigArg()})
		return exitOK
	}
	if !(len(args) == 2 || adoptConfigArg() && len(args) == 4 && args[2] == "-c" && filepath.IsAbs(args[3])) || args[0] != "--handover-fd" {
		return exitUsage
	}
	n, err := strconv.ParseUint(args[1], 10, 31)
	if err != nil {
		return exitUsage
	}
	f := os.NewFile(uintptr(n), "handover")
	if f == nil {
		return exitUsage
	}
	b, err := io.ReadAll(io.LimitReader(f, adoptPayloadLimit+1))
	f.Close()
	var p adoptPayload
	if err != nil || len(b) > adoptPayloadLimit || json.Unmarshal(b, &p) != nil || !p.valid() {
		e.errf("adopt build: no handover")
		return exitUsage
	}
	return p.run(e)
}

func (p adoptPayload) valid() bool {
	return filepath.IsAbs(p.Config) && filepath.IsAbs(p.StateDir) && filepath.IsAbs(p.From) && p.FromSHA != "" && p.ExpectSHA != "" && p.LockFD <= 1<<30
}

var adoptReturnConfigWait = 30 * time.Second

func (p adoptPayload) run(e env) int {
	if p.Mode == "service" && legacyBudgetEvidence(localServiceHost(), p.StateDir) {
		e.errf("adopt build: armed or unavailable service budget refuses inherited continuation; no build returned")
		return exitFailed
	}

	if p.Mode == "background" {
		e.stdout, e.stderr = io.Discard, io.Discard
	}
	if p.Mode == "foreground" && !p.JSONChecks {
		e = plainChecks(e)
	}
	returning := p.Returning != ""
	cfg, err := config.Load(p.Config)
	for deadline := time.Now().Add(adoptReturnConfigWait); err != nil && returning && time.Now().Before(deadline); {
		time.Sleep(time.Second)
		cfg, err = config.Load(p.Config)
	}
	if err != nil {
		return p.back(e, "the configuration could not be loaded by the new build")
	}
	if p.Loop == "" {
		p.Loop = cfg.Loop.Name
	}
	if cfg.Loop.StateDir != p.StateDir {
		if !returning {
			return p.back(e, "the configuration's state_dir changed; restart the daemon deliberately to apply it")
		}
		keepStateDir(cfg, p.StateDir)
	}
	if p.ExpectedStateDir != "" && !returning {
		if actual, err := canonicalFuturePath(cfg.Loop.StateDir); err != nil || actual != p.ExpectedStateDir {
			return p.back(e, "the state directory changed; remove and reinstall the service explicitly")
		}
	}
	if processExecutableImage == nil || processExecutableImage.Digest() != p.ExpectSHA {
		return p.back(e, "the installed build changed during the switch")
	}
	lease := &ownerLease{thread: p.OwnerThread, generation: p.OwnerGeneration, identity: os.Getenv("BB_THREAD_ID")}
	if err := checkOwnership(p.StateDir, lease); err != nil {
		if errors.Is(err, errOwnershipMoved) {
			noteOwnershipStop(p.StateDir, time.Now())
		}
		noteAdoption(p.StateDir, p.Loop, adoptRecord{Outcome: adoptHandedOff, Mode: p.Mode, From: p.fromID(), To: p.toID(), Reason: "the loop's owner changed during the switch; the daemon exited as it does at any check"})
		return ownershipError(e, err)
	}
	if !returning {
		if err := checkTransferSources(cfg, false); err != nil {
			return p.back(e, "a transfer of the loop's sources is pending")
		}
	}
	daemonLock, err := lock.Inherit(uintptr(p.LockFD), filepath.Join(p.StateDir, lock.Daemon+".lock"))
	if err != nil {
		return p.back(e, "the daemon lock was not handed over")
	}
	if returning {
		noteAdoption(p.StateDir, p.Loop, adoptRecord{Outcome: adoptReturned, Mode: p.Mode, From: p.fromID(), To: adoptBuildID{Label: version, SHA256: p.ExpectSHA}, Reason: p.Returning})
	} else {
		noteAdoption(p.StateDir, p.Loop, adoptRecord{Outcome: adoptAdopted, Mode: p.Mode, From: p.fromID(), To: p.toID()})
	}
	monitor, err := daemoninfo.Start(p.StateDir, version, false)
	if err != nil {
		e.errf("warning: live daemon diagnostics unavailable; supervision will continue")
	} else {
		defer monitor.Close()
		if adoptConfigArg() {
			monitor.Continue(timeOrZero(p.DaemonStartedAt), timeOrZero(p.DaemonLastPassStartedAt), timeOrZero(p.DaemonLastPassAt))
		}
	}
	defer daemonLock.Release()
	defer adoptedSupervisor(p.StateDir)()
	a := newBuildAdopter(p.Config, p.StateDir, p.Mode, p.ExpectedStateDir, daemonLock)
	a.jsonChecks = p.JSONChecks
	if adoptConfigArg() {
		a.diskSeed = p.DiskEpisode.watch()
	}
	return daemonLoop(e, cfg, p.Config, false, lease, monitor, a)
}

func keepStateDir(cfg *config.Config, dir string) {
	cfg.Loop.StateDir = dir
	cfg.MarkSourcesStale()
}

func (p adoptPayload) fromID() adoptBuildID {
	return adoptBuildID{Label: dockBuildLabel(p.FromLabel), SHA256: p.FromSHA}
}

func (p adoptPayload) toID() adoptBuildID {
	return adoptBuildID{Label: version, SHA256: p.ExpectSHA}
}

func (p adoptPayload) back(e env, reason string) int {
	if p.Returning != "" {
		return p.giveUp(e, reason)
	}
	earlier, why := openEarlierBuild(p.From, p.FromSHA)
	if earlier == nil {
		return p.giveUp(e, reason+"; the earlier build cannot be returned to: "+why)
	}
	defer earlier.close()
	self := p.From
	if processExecutableImage != nil {
		self = processExecutableImage.Path
	}
	argv0 := self
	if len(os.Args) > 0 && filepath.IsAbs(os.Args[0]) {
		argv0 = os.Args[0]
	}
	r := p
	r.From, r.FromSHA, r.FromLabel, r.ExpectSHA, r.Returning, r.ConfigArg = self, p.ExpectSHA, version, p.FromSHA, reason, adoptConfigArg()
	_ = handover(r, argv0, p.ConfigArg && adoptConfigArg(), func(argv []string, keep []*os.File) error {
		return execAdoptCandidate(earlier, argv, os.Environ(), keep)
	})
	return p.giveUp(e, reason+"; returning to the earlier build failed")
}

func openEarlierBuild(path, sha string) (*adoptCandidate, string) {
	f, err := snapshot.Open(path)
	if err != nil {
		return nil, "its file is gone"
	}
	c := &adoptCandidate{path: path, file: f, sha: sha}
	if got, err := adoptDigestFile(f); err != nil || got != sha {
		c.close()
		return nil, "its file changed"
	}
	if reason := adoptFileRefusal(f); reason != "" {
		c.close()
		return nil, reason
	}
	if reason := adoptDirsRefusal([]string{filepath.Dir(path)}); reason != "" {
		c.close()
		return nil, reason
	}
	return c, ""
}

func (p adoptPayload) giveUp(e env, reason string) int {
	noteAdoption(p.StateDir, p.Loop, adoptRecord{Outcome: adoptFailed, Mode: p.Mode, From: p.fromID(), To: p.toID(), Reason: reason + "; no supervisor is running, start supervision again"})
	e.errf("adopt build: %s", reason)
	return exitFailed
}

func launchExecutable() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	if len(os.Args) == 0 || os.Args[0] == "" {
		return self, nil
	}
	arg := os.Args[0]
	var p string
	switch {
	case filepath.IsAbs(arg):
		p = arg
	case filepath.Base(arg) != arg:
		p, _ = filepath.Abs(arg)
	default:
		if found, err := exec.LookPath(arg); err == nil {
			p, _ = filepath.Abs(found)
		}
	}
	if p == "" {
		return self, nil
	}
	a, err1 := os.Stat(p)
	b, err2 := os.Stat(self)
	if err1 != nil || err2 != nil || !os.SameFile(a, b) {
		return self, nil
	}
	return p, nil
}

func (a *buildAdopter) followMode(cfg *config.Config) string {
	switch {
	case a == nil:
		return "unavailable: this daemon runs in dry-run mode"
	case a.off != "":
		return "unavailable: " + a.off
	}
	switch setting := cfg.Loop.Daemon.AdoptInstalledBuild; {
	case setting == nil:
		return "moved_link"
	case *setting:
		return "any_install"
	default:
		return "off"
	}
}

func optionalTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}

func timeOrZero(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

func (a *buildAdopter) watch(m *daemoninfo.Server) {
	if a != nil {
		a.monitor = m
	}
}

var adoptEarlierForm string

func adoptConfigArg() bool { return adoptEarlierForm == "" }
