package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/claim"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/inbox"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/lock/admission"
	"github.com/looptender/looptender/internal/loopmsg"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/userdir"
	"gopkg.in/yaml.v3"
)

type migratePlace struct {
	Base   string `json:"base"`
	From   string `json:"from,omitempty"`
	To     string `json:"to,omitempty"`
	Status string `json:"status"`
	Action string `json:"action"`
	Done   bool   `json:"done,omitempty"`
}

type migrateRefusal struct {
	Code    string `json:"code"`
	Path    string `json:"path,omitempty"`
	Loop    string `json:"loop,omitempty"`
	Message string `json:"message"`
}

type migrateOutput struct {
	SchemaVersion int              `json:"schemaVersion"`
	Operation     string           `json:"operation"`
	DryRun        bool             `json:"dryRun"`
	Outcome       string           `json:"outcome"`
	Places        []migratePlace   `json:"places"`
	Refusals      []migrateRefusal `json:"refusals"`
	References    int              `json:"registryReferencesRewritten"`
	Message       string           `json:"message,omitempty"`
}

const (
	migrateWalkLimit = 200000
	migrateHoldLimit = 4096
)

var migrateLockWait = 3 * time.Second

var migrateLockNames = func() map[string]bool {
	names := map[string]bool{admission.Name: true}
	for _, n := range []string{lock.Tick, lock.Daemon, lock.Control, lock.Service, lock.Launch, lock.CursorOperation, "turn", "acp-send", panelOpenLock, panelServerLock, notifyMenuLock, menuLoginLock, menuOpenLock, handoffRequestLock, cortexProjectsLock, "routes", registry.LockName, inbox.LockName, loopmsg.LockName, "incident", "delivery", report.SessionpipeLock, "graph", clientsLock, "telegram", telegramPollLock, claim.LockName, away.LockName, nativelane.RequestLockName} {
		names[n+".lock"] = true
	}
	return names
}()

var migrateHoldFile, migrateHeldFile = lock.HoldFile, lock.HeldFile

type migrateAdmissionGuard interface {
	Release() admission.ReleaseResult
}

var migrateAdmissionProbe = func(ctx context.Context, dir string) (migrateAdmissionGuard, error) {
	g, e := admission.TryHoldExisting(ctx, dir)
	if e != nil {
		return nil, e
	}
	return g, nil
}
var errMigrateCleanup = errors.New("Admission lock cleanup could not be fully verified.")

var migrateClaimLock = regexp.MustCompile(`^[0-9a-f]{32}(-record)?\.lock$`)

func migrateIsLock(name string) bool {
	if strings.HasPrefix(name, "._") {
		return false
	}
	return migrateLockNames[name] || migrateClaimLock.MatchString(name)
}

var migrateHoldLocks = runtime.GOOS != "windows"

var migrateBeforeMoves, migrateBeforeRewrite func()

func migrateCommand(e env, args []string) int {
	fl := flag.NewFlagSet("migrate", flag.ContinueOnError)
	fl.SetOutput(e.stderr)
	apply := fl.Bool("apply", false, "move the directories; without it, only say what would be done")
	undo := fl.Bool("undo", false, "move the directories back to the earlier name (with --apply)")
	asJSON := fl.Bool("json", false, "print versioned JSON")
	if fl.Parse(args) != nil {
		return exitUsage
	}
	if fl.NArg() != 0 {
		e.errf("usage: looptender migrate [--undo] [--apply] [--json]")
		return exitUsage
	}
	out := migrateOutput{SchemaVersion: 1, Operation: "move", DryRun: !*apply, Places: []migratePlace{}, Refusals: []migrateRefusal{}}
	if *undo {
		out.Operation = "undo"
	}
	var held *migrateHeld
	finish := func(code int) int {
		if held != nil && held.release() != nil {
			if out.Outcome != "refused" {
				out.Outcome = "failed"
			}
			code = exitFailed
			if !strings.Contains(out.Message, errMigrateCleanup.Error()) {
				out.Message += " " + errMigrateCleanup.Error()
			}
		}
		if *asJSON {
			if json.NewEncoder(e.stdout).Encode(out) != nil {
				return exitFailed
			}
			return code
		}
		migratePrint(e, out)
		return code
	}
	places, err := userdir.Places()
	if err != nil {
		out.Outcome, out.Message = "failed", err.Error()
		return finish(exitFailed)
	}
	held = &migrateHeld{hold: *apply && migrateHoldLocks}
	defer held.release()

	var todo, done []userdir.Place
	var walked []string
	for _, p := range places {
		mp := migratePlace{Base: p.Base, Status: string(p.Status), Action: "none"}
		from, to, moves, finished := p.Earlier, p.Current, userdir.Earlier, userdir.Moved
		if *undo {
			from, to, moves, finished = p.Current, p.Earlier, userdir.Moved, userdir.Earlier
		}
		switch p.Status {
		case moves:
			mp.Action, mp.From, mp.To = "move", from, to
		case userdir.Interrupted:
			mp.Action, mp.From, mp.To = "finish", p.Current, to
		case finished:
			done = append(done, p)
		case userdir.Both, userdir.Blocked:
			out.Refusals = append(out.Refusals, migrateRefusal{Code: string(p.Status), Path: p.Base, Message: p.Describe()})
		}
		if mp.Action != "none" {
			todo = append(todo, p)
			holds := p.Earlier
			if p.Status != userdir.Earlier {
				holds = p.Current
			}
			walked = append(walked, holds)
			out.Refusals = append(out.Refusals, held.inUse(holds)...)
			if !*undo && p.Status == userdir.Earlier {
				if err := p.CanLink(); err != nil {
					out.Refusals = append(out.Refusals, migrateRefusal{Code: "no_link", Path: p.Base, Message: "a link cannot be made here, and without one a build from before the rename and paths recorded with the earlier name would not find the files. On Windows, making a link needs Developer Mode or an elevated prompt"})
				}
			}
		}
		out.Places = append(out.Places, mp)
	}
	if len(todo) > 0 {
		out.Refusals = append(out.Refusals, held.loopsInUse(places, walked)...)
		if *undo {
			out.Refusals = append(out.Refusals, migrateNamesCurrent(places, todo)...)
		}
	}
	if len(out.Refusals) > 0 {
		out.Outcome = "refused"
		return finish(exitFailed)
	}
	pending, err := migrateRebase(places, done, *undo, true)
	if err != nil {
		out.Outcome, out.Message = "failed", "The loop registry could not be read: "+err.Error()+"."
		return finish(exitFailed)
	}
	switch {
	case len(todo) == 0 && pending == 0:
		if *apply {
			for _, p := range places {
				p.Finish()
			}
		}
		out.Outcome = "nothing_to_do"
		return finish(exitOK)
	case !*apply:
		out.Outcome, out.References = "ready", pending
		return finish(exitOK)
	}

	if migrateBeforeMoves != nil {
		migrateBeforeMoves()
	}
	var moved []userdir.Place
	var failed error
	var failedAt userdir.Place
	for _, p := range userdir.InMoveOrder(todo, *undo) {
		move := p.Move
		if *undo {
			move = p.MoveBack
		}
		if err := move(); err != nil {
			failed, failedAt = err, p
			break
		}
		moved = append(moved, p)
		for i := range out.Places {
			if out.Places[i].Base == p.Base {
				out.Places[i].Done = true
			}
		}
	}
	cleanupErr := held.release()
	if migrateBeforeRewrite != nil {
		migrateBeforeRewrite()
	}
	n, rerr := migrateRebase(places, append(done, moved...), *undo, false)
	out.References = n
	movedText := migrateMovedText(moved)
	switch {
	case cleanupErr != nil:
		out.Outcome = "failed"
		out.Message = movedText + errMigrateCleanup.Error()
		if failed != nil {
			out.Message += " A subsequent move failed: " + failed.Error() + "."
		}
		if rerr != nil {
			out.Message += " Reference rebasing also failed: " + rerr.Error() + "."
		} else {
			out.Message += " Reference rebasing was attempted for the actual moved places."
		}
		out.Message += " Final cleanup (Finish) was skipped; any remaining continuation state was left untouched. Inspect ownership before continuing."
		return finish(exitFailed)
	case failed != nil:
		out.Outcome = "failed"
		out.Message = movedText + failedAt.Base + " was not moved: " + failed.Error() + "."
		if errors.Is(failed, userdir.ErrNoLink) {
			out.Message = movedText + "A link could not be made in " + failedAt.Base + ", so nothing there was moved: without the link, a build from before the rename and paths recorded with the earlier name would not find the files. On Windows, making a link needs Developer Mode or an elevated prompt."
		}
		if rerr != nil {
			out.Message += " The loop registry could not be updated either: " + rerr.Error() + "."
		}
		out.Message += " Run the same command again to finish; what is done is kept."
		return finish(exitFailed)
	case rerr != nil:
		out.Outcome, out.Message = "failed", movedText+"The loop registry could not be updated: "+rerr.Error()+". Run the same command again: it rewrites what is left."
		return finish(exitFailed)
	}
	for _, p := range places {
		userdir.PlaceAt(p.Base).Finish()
	}
	out.Outcome = "done"
	return finish(exitOK)
}

func migrateMovedText(moved []userdir.Place) string {
	if len(moved) == 0 {
		return "Nothing was moved. "
	}
	var bases []string
	for _, p := range moved {
		bases = append(bases, p.Base)
	}
	return "Moved " + strings.Join(bases, " and ") + ". "
}

type migrateHeld struct {
	afterProbe func()
	now        func() time.Time
	hold       bool
	locks      []*lock.Lock
	admissions []migrateAdmissionGuard
	cleanup    error
	slow       bool
}

func (h *migrateHeld) release() error {
	for _, l := range h.locks {
		_ = l.Release()
	}
	h.locks = nil
	for _, g := range h.admissions {
		if g.Release().Err() != nil {
			h.cleanup = errMigrateCleanup
		}
	}
	h.admissions = nil
	return h.cleanup
}

var (
	errLockSlow = errors.New("it could not be tried in time")
	errStopWalk = errors.New("stopped")
)

type migrateProbeResult struct {
	generic   *lock.Lock
	admission migrateAdmissionGuard
	busy      bool
	err       error
}

func releaseMigrateProbe(r migrateProbeResult) error {
	if r.generic != nil {
		_ = r.generic.Release()
	}
	if r.admission != nil && r.admission.Release().Err() != nil {
		return errMigrateCleanup
	}
	return nil
}
func (h *migrateHeld) probe(path string) (bool, error) {
	if h.hold && len(h.locks)+len(h.admissions) >= migrateHoldLimit {
		return false, errors.New("too many locks to hold")
	}
	isAdmission := filepath.Base(path) == admission.Name
	hold, held, probe, retaining := migrateHoldFile, migrateHeldFile, migrateAdmissionProbe, h.hold
	now := time.Now
	if h.now != nil {
		now = h.now
	}
	until := now().Add(migrateLockWait)
	ctx, cancel := context.WithDeadline(context.Background(), until)
	defer cancel()
	done := make(chan migrateProbeResult)
	abandoned := make(chan struct{})
	go func() {
		var r migrateProbeResult
		switch {
		case isAdmission:
			r.admission, r.err = probe(ctx, filepath.Dir(path))
		case retaining:
			r.generic, r.err = hold(path)
		default:
			r.busy, r.err = held(path)
		}
		select {
		case done <- r:
		case <-abandoned:
			_ = releaseMigrateProbe(r)
		}
	}()
	var r migrateProbeResult
	select {
	case r = <-done:
		if h.afterProbe != nil {
			h.afterProbe()
		}
		if ctx.Err() != nil || !now().Before(until) {
			if releaseMigrateProbe(r) != nil {
				h.cleanup = errMigrateCleanup
			}
			h.slow = true
			return true, errLockSlow
		}
	case <-ctx.Done():
		close(abandoned)
		h.slow = true
		return true, errLockSlow
	}
	owned := r.generic != nil || r.admission != nil
	if r.err != nil && owned {
		if releaseMigrateProbe(r) != nil {
			h.cleanup = errMigrateCleanup
		}
		return false, errors.New("probe returned an uncertain owned result")
	}
	if isAdmission {
		switch r.err {
		case admission.ErrBusy:
			return true, nil
		case admission.ErrAbsent:
			return false, nil
		case nil:
			if r.admission == nil {
				return false, errors.New("missing admission probe ownership")
			}
		default:
			return false, r.err
		}
		if retaining {
			h.admissions = append(h.admissions, r.admission)
			return false, nil
		}
		if releaseMigrateProbe(r) != nil {
			h.cleanup = errMigrateCleanup
			return false, errMigrateCleanup
		}
		return false, nil
	}
	switch r.err {
	case lock.ErrHeld:
		return true, nil
	case nil:
	case os.ErrNotExist:
		return false, nil
	default:
		if errors.Is(r.err, os.ErrNotExist) {
			return false, nil
		}
		return false, r.err
	}
	if retaining {
		if r.generic == nil {
			return false, errors.New("missing probe ownership")
		}
		h.locks = append(h.locks, r.generic)
	}
	return r.busy, nil
}

func (h *migrateHeld) inUse(root string) []migrateRefusal {
	if h.slow {
		return nil
	}
	var out []migrateRefusal
	busyCount, services, seen := 0, 0, 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if seen++; seen > migrateWalkLimit {
			return errors.New("too many entries")
		}
		name := d.Name()
		if !d.Type().IsRegular() && name != admission.Name {
			return nil
		}
		switch {
		case migrateIsLock(name):
			busy, err := h.probe(path)
			if errors.Is(err, errLockSlow) {
				out = append(out, migrateRefusal{Code: "lock_not_tried", Path: path, Message: "this lock could not be tried in " + migrateLockWait.String() + " (the file system may not support locks well), so acquisition and cleanup settlement remain unknown; this entire migration is refused without moves"})
				h.slow = true
				return errStopWalk
			}
			if err != nil {
				return err
			}
			if busy {
				if busyCount++; busyCount <= 5 {
					out = append(out, migrateRefusal{Code: "in_use", Path: path, Message: migrateLockMeaning(root, path)})
				}
			}
		case strings.HasPrefix(name, "service-") && strings.HasSuffix(name, ".json"):
			if services++; services <= 5 {
				out = append(out, migrateRefusal{Code: "service_installed", Path: filepath.Dir(path), Message: "a loop kept here has an installed service, which names its files by their full path. Remove the service (looptender service remove), move, then install it again"})
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStopWalk) {
		out = append(out, migrateRefusal{Code: "not_inspected", Path: root, Message: "it could not be looked through for files in use, so it is not moved"})
	}
	if extra := busyCount + services - len(out); extra > 0 && err == nil {
		out = append(out, migrateRefusal{Code: "in_use", Path: root, Message: fmt.Sprintf("and %d more in use", extra)})
	}
	return out
}

func migrateLockMeaning(root, path string) string {
	rel, _ := filepath.Rel(root, path)
	dir, name := filepath.Split(filepath.ToSlash(rel))
	switch {
	case strings.HasPrefix(dir, "sessions/"):
		return "a check is running: it holds a session claim"
	case strings.HasPrefix(dir, "panel/") && name == clientsLock+".lock":
		return "the BB plugin or the macOS menu is recording which version it is; try again in a moment"
	case strings.HasPrefix(dir, "panel/"):
		return "the panel is running; stop it with looptender panel stop"
	case strings.HasPrefix(dir, "registry/"):
		return "the loop registry is being changed"
	case strings.HasPrefix(dir, "telegram/") && name == telegramPollLock+".lock":
		return "the Telegram poller is running; stop it first"
	case strings.HasPrefix(dir, "telegram/"):
		return "Telegram pairing state is being changed"
	case dir == "" && name == "routes.lock":
		return "the standard route list is being changed"
	case name == lock.Daemon+".lock":
		return "a daemon is running for a loop kept here; stop it or remove its service first"
	case name == lock.Tick+".lock":
		return "a check is running for a loop kept here"
	case name == nativelane.RequestLockName+".lock":
		return "a lane is being requested for a loop kept here; try again in a moment"
	}
	return "a process holds this lock"
}

func (h *migrateHeld) loopsInUse(places []userdir.Place, walked []string) []migrateRefusal {
	type loop struct{ name, stateDir string }
	seen := map[string]bool{}
	var loops []loop
	add := func(name, stateDir string) {
		key := session.CleanPath(stateDir)
		if key == "" || seen[key] || len(loops) >= 4*maxOtherLoops {
			return
		}
		for _, root := range walked {
			if pathWithin(session.CleanPath(root), key) {
				return
			}
		}
		seen[key] = true
		loops = append(loops, loop{name, key})
	}
	for _, dir := range migrateRegistries(places) {
		if f, err := registry.Load(dir); err == nil {
			for _, entry := range f.Entries {
				add(entry.Loop, entry.StateDir)
			}
		}
	}
	for _, p := range places {
		for _, name := range []string{userdir.LegacyName, userdir.Name} {
			for _, s := range session.All(filepath.Join(p.Base, name, "sessions"), maxOtherLoops) {
				add(s.Loop, s.StateDir)
			}
		}
	}
	sort.Slice(loops, func(i, j int) bool { return loops[i].name < loops[j].name })
	var out []migrateRefusal
	if h.slow {
		return out
	}
	for _, l := range loops {
		for _, probe := range []struct{ name, message string }{
			{lock.Daemon, "its daemon is running; stop it or remove its service first"},
			{lock.Tick, "it is being checked right now; try again in a moment"},
		} {
			busy, err := h.probe(filepath.Join(l.stateDir, probe.name+".lock"))
			if errors.Is(err, errLockSlow) {
				out = append(out, migrateRefusal{Code: "lock_not_tried", Loop: l.name, Message: "its " + probe.name + " lock could not be tried in " + migrateLockWait.String() + "; acquisition and cleanup settlement remain unknown, so this entire migration is refused without moves"})
				h.slow = true
				return out
			}
			if err != nil {
				out = append(out, migrateRefusal{Code: "not_inspected", Loop: l.name, Message: "whether it is running could not be told"})
				break
			}
			if busy {
				out = append(out, migrateRefusal{Code: "loop_running", Loop: l.name, Message: probe.message})
			}
		}
	}
	return out
}

func migrateRegistries(places []userdir.Place) []string {
	var dirs []string
	seen := map[string]bool{}
	add := func(dir string) {
		if key := session.CleanPath(dir); key != "" && !seen[key] {
			if _, err := os.Lstat(key); err == nil {
				seen[key] = true
				dirs = append(dirs, key)
			}
		}
	}
	if len(places) > 0 {
		add(filepath.Join(places[0].Base, userdir.LegacyName, "registry"))
		add(filepath.Join(places[0].Base, userdir.Name, "registry"))
	}
	if dir, _, err := envvar.RegistryDir.Path(); err == nil && dir != "" {
		add(dir)
	}
	return dirs
}

func migrateRebase(places, in []userdir.Place, undo, dryRun bool) (int, error) {
	if len(in) == 0 {
		return 0, nil
	}
	rewrite := func(path string) string {
		for _, p := range in {
			if moved := p.Rewrite(path, undo); moved != path {
				return moved
			}
		}
		return path
	}
	total := 0
	for _, dir := range migrateRegistries(places) {
		n, err := registry.Rebase(dir, rewrite, dryRun)
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

func migratePrint(e env, out migrateOutput) {
	w := e.stdout
	moving := "to " + userdir.Name
	if out.Operation == "undo" {
		moving = "back to " + userdir.LegacyName
	}
	for _, p := range out.Places {
		switch {
		case p.Action == "none":
			fmt.Fprintf(w, "%s: nothing to move (%s)\n", p.Base, migrateStatusText(p.Status, out.Operation))
		case p.Done && p.Action == "finish":
			fmt.Fprintf(w, "Finished the move in %s: the files are in %s\n", p.Base, p.To)
		case p.Done:
			fmt.Fprintf(w, "Moved %s to %s\n", p.From, p.To)
		case p.Action == "finish":
			fmt.Fprintf(w, "Would finish an interrupted move in %s: the files are in %s\n", p.Base, p.From)
		default:
			fmt.Fprintf(w, "Would move %s to %s\n", p.From, p.To)
		}
	}
	for _, r := range out.Refusals {
		where := r.Path
		if r.Loop != "" {
			where = "loop " + r.Loop
		}
		fmt.Fprintf(w, "Not moved: %s: %s.\n", where, r.Message)
	}
	switch out.Outcome {
	case "refused":
		fmt.Fprintln(w, "Nothing was changed.")
	case "nothing_to_do":
		fmt.Fprintln(w, "Nothing to do.")
	case "ready":
		moves := false
		for _, p := range out.Places {
			moves = moves || p.Action != "none"
		}
		if out.References > 0 {
			fmt.Fprintf(w, "Would rewrite %d loop registry reference(s) left from an earlier run.\n", out.References)
		}
		if !moves {
			fmt.Fprintln(w, "Nothing was changed. Run the same command with --apply to finish.")
			break
		}
		if out.Operation == "undo" {
			fmt.Fprintf(w, "The link under the earlier name would be removed and the directory renamed back. Nothing was changed. Run looptender migrate --undo --apply to move %s.\n", moving)
		} else {
			fmt.Fprintf(w, "A link named %s would be left in place of each directory, so builds from before the rename and paths recorded with that name keep working. Nothing was changed. Run looptender migrate --apply to move %s.\n", userdir.LegacyName, moving)
		}
	case "done":
		if out.References > 0 {
			fmt.Fprintf(w, "Rewrote %d loop registry reference(s) to the new place.\n", out.References)
		}
		if out.Operation == "undo" {
			fmt.Fprintln(w, "Done. The directories are under the earlier name again.")
		} else {
			fmt.Fprintf(w, "Done. Each %s is now a link to %s beside it; keep the link while any configuration, script or service names the earlier path. looptender migrate --undo --apply moves everything back.\n", userdir.LegacyName, userdir.Name)
		}
	case "failed":
		fmt.Fprintln(w, out.Message)
	}
}

func migrateStatusText(status, operation string) string {
	switch userdir.Status(status) {
	case userdir.Fresh:
		return "no directory of either name"
	case userdir.Current:
		return "already under " + userdir.Name + ", and was never moved"
	case userdir.Moved:
		if operation == "undo" {
			return "moved, with " + userdir.LegacyName + " a link to " + userdir.Name
		}
		return "already moved"
	case userdir.Earlier:
		if operation == "undo" {
			return "already under " + userdir.LegacyName
		}
		return "under " + userdir.LegacyName + ", and was never moved"
	}
	return status
}

func migrateNamesCurrent(places, todo []userdir.Place) []migrateRefusal {
	var configs []string
	seen := map[string]bool{}
	add := func(path string) {
		if key := session.CleanPath(path); key != "" && !seen[key] {
			seen[key] = true
			configs = append(configs, path)
		}
	}
	for _, p := range todo {
		for _, pattern := range []string{"*.yaml", filepath.Join("loops", "*", "*.yaml")} {
			found, _ := filepath.Glob(filepath.Join(p.Current, pattern))
			for _, f := range found {
				add(f)
			}
		}
	}
	for _, dir := range migrateRegistries(places) {
		if f, err := registry.Load(dir); err == nil {
			for _, entry := range f.Entries {
				add(entry.ConfigPath)
			}
		}
	}
	for _, p := range places {
		for _, name := range []string{userdir.LegacyName, userdir.Name} {
			for _, s := range session.All(filepath.Join(p.Base, name, "sessions"), 4*maxOtherLoops) {
				add(s.Config)
			}
		}
	}
	home, _ := os.UserHomeDir()
	var out []migrateRefusal
	for _, path := range configs {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			continue
		}
		raw, err := snapshot.ReadFile(path)
		if err != nil {
			continue
		}
		var doc any
		if yaml.Unmarshal(raw, &doc) != nil {
			continue
		}
		var named []string
		migrateStrings(doc, func(s string) {
			if strings.HasPrefix(s, "~/") && home != "" {
				s = filepath.Join(home, s[2:])
			}
			if !filepath.IsAbs(s) {
				return
			}
			for _, p := range todo {
				if p.Under(s, userdir.Name) {
					named = append(named, s)
					return
				}
			}
		})
		if len(named) > 0 {
			sort.Strings(named)
			if len(named) > 3 {
				named = append(named[:3], fmt.Sprintf("and %d more", len(named)-3))
			}
			out = append(out, migrateRefusal{Code: "names_current_path", Path: path, Message: "this loop configuration names " + strings.Join(named, ", ") + ", under " + userdir.Name + "; after moving back that path would not exist and the loop's files would be left behind. Change it to a path under " + userdir.LegacyName + " or to a relative one first, or keep the directories as they are"})
		}
		if len(out) >= 10 {
			break
		}
	}
	return out
}

func migrateStrings(v any, f func(string)) {
	switch t := v.(type) {
	case string:
		f(t)
	case []any:
		for _, x := range t {
			migrateStrings(x, f)
		}
	case map[string]any:
		for _, x := range t {
			migrateStrings(x, f)
		}
	case map[any]any:
		for _, x := range t {
			migrateStrings(x, f)
		}
	}
}
