package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/snapshot"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/winbatch"
)

const (
	envTurnDir   = "KEEPGOING_RUN_TURN_DIR"
	envTurnArgv  = "KEEPGOING_RUN_TURN_ARGV"
	envTurnKey   = "KEEPGOING_RUN_TURN_KEY"
	envTurnStdin = "KEEPGOING_RUN_TURN_STDIN"
	envTurnUnset = "KEEPGOING_RUN_TURN_UNSET"
)

func MaybeRunTurn() {
	if os.Getenv(envTurnProbe) != "" {
		fmt.Println(turnProtocol)
		os.Exit(0)
	}
	dir := os.Getenv(envTurnDir)
	if dir == "" {
		return
	}
	var argv []string
	if err := json.Unmarshal([]byte(os.Getenv(envTurnArgv)), &argv); err != nil || len(argv) == 0 {
		os.Exit(2)
	}
	key := os.Getenv(envTurnKey)
	if !validStopID(key) {
		os.Exit(2)
	}
	terminate, err := ownedTerminator()
	if err != nil {
		os.Exit(2)
	}
	turnKey = key
	if !holdTurnLock(dir) {
		os.Exit(2)
	}
	if rec, err := Dir(dir).record(); err != nil || rec.StopKey != key || rec.Abandoned {
		if onDecline != nil {
			onDecline()
		}
		os.Exit(2)
	}
	if snapshot.WriteFileAtomic(filepath.Join(dir, startedName), []byte(key), 0o600, false) != nil {
		os.Exit(2)
	}
	stopAll := func() error {
		cancelOwnedChild()
		killOwnedChild()
		return terminate()
	}
	drainStopWatcher = startStopWatcher(Dir(dir), key, stopAll)
	code := runOwnedTurn(dir, argv, os.Getenv(envTurnACP), drainStopWatcher)
	os.Exit(code)
}

func runOwnedTurn(dir string, argv []string, acp string, drain func() bool) int {
	defer drain()
	if acp != "" {
		return runAntigravityACPTurn(dir, argv, acp)
	}
	return runTurn(dir, argv)
}

func runTurn(dir string, argv []string) int {
	source := filepath.Join(dir, "prompt")
	if os.Getenv(envTurnStdin) == "none" {
		source = os.DevNull
	}
	open := snapshot.Open
	if source == os.DevNull {
		open = os.Open
	}
	stdin, err := open(source)
	if err != nil {
		return 2
	}
	defer stdin.Close()
	stdout, err := snapshot.OpenRegularFile(filepath.Join(dir, "stdout"), os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
	if err != nil {
		return 2
	}
	defer stdout.Close()
	stderr, err := snapshot.OpenRegularFile(filepath.Join(dir, "stderr"), os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
	if err != nil {
		return 2
	}
	defer stderr.Close()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	cmd.Env = turnChildEnv()
	code := 0
	winbatch.Quote(cmd)
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			fmt.Fprintln(stderr, "keepgoing turn wrapper:", err)
			code = 127
		}
	}
	stdin.Close()
	stdout.Close()
	stderr.Close()
	tmp := filepath.Join(dir, "exit.tmp")
	if snapshot.WriteRegular(tmp, []byte(strconv.Itoa(code)+"\n"), 0o600) == nil {
		if publishExit(dir, tmp) == nil {
			emitHeadlessExitWakeHint(dir)
		}
	}
	return code
}

func withUnset(env, names []string) []string {
	if len(names) == 0 {
		return env
	}
	return append(env, envTurnUnset+"="+strings.Join(names, ","))
}

func turnChildEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if !strings.EqualFold(name, envTurnDir) && !strings.EqualFold(name, envTurnArgv) && !strings.EqualFold(name, envTurnKey) && !strings.EqualFold(name, envTurnACP) && !strings.EqualFold(name, envTurnProbe) && !strings.EqualFold(name, envTurnStdin) && !strings.EqualFold(name, envTurnUnset) {
			env = append(env, kv)
		}
	}
	return env
}

func wrapperCommand(argv []string, workdir, dir string, env []string, acp string) (*exec.Cmd, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(argv)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(self)
	configureWrapper(cmd)
	cmd.Dir = workdir
	unset := map[string]bool{}
	var configured []string
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		if !strings.EqualFold(name, envTurnUnset) {
			configured = append(configured, kv)
			continue
		}
		for _, n := range strings.Split(value, ",") {
			if n != "" {
				unset[strings.ToUpper(n)] = true
			}
		}
	}
	var inherited []string
	for _, kv := range envvar.WithoutSupervisorSession(os.Environ()) {
		if name, _, _ := strings.Cut(kv, "="); !unset[strings.ToUpper(name)] && !strings.EqualFold(name, envTurnUnset) {
			inherited = append(inherited, kv)
		}
	}
	for _, kv := range append(inherited, configured...) {
		if name, _, _ := strings.Cut(kv, "="); !strings.EqualFold(name, envTurnACP) {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, envTurnDir+"="+dir, envTurnArgv+"="+string(encoded))
	if acp != "" {
		cmd.Env = append(cmd.Env, envTurnACP+"="+acp)
	}
	return cmd, nil
}

var (
	turnLockHeld *lock.Lock
	turnKey      string
)

var afterPublish, onDecline func()

var drainStopWatcher func() bool

var (
	ownedChildMu     sync.Mutex
	ownedChildKill   func()
	ownedChildCancel func()
)

func registerOwnedChildTerminator(fn func()) func() {
	ownedChildMu.Lock()
	ownedChildKill = fn
	ownedChildMu.Unlock()
	return func() {
		ownedChildMu.Lock()
		ownedChildKill = nil
		ownedChildMu.Unlock()
	}
}

func registerOwnedChildCanceller(fn func()) {
	ownedChildMu.Lock()
	ownedChildCancel = fn
	ownedChildMu.Unlock()
}

func cancelOwnedChild() {
	ownedChildMu.Lock()
	fn := ownedChildCancel
	ownedChildMu.Unlock()
	if fn != nil {
		fn()
	}
}

func killOwnedChild() {
	ownedChildMu.Lock()
	fn := ownedChildKill
	ownedChildMu.Unlock()
	if fn != nil {
		fn()
	}
}

var errStoppedTurn = errors.New("runner: turn was stopped; no exit code is published")

var beforeExitRename, afterExitRename, afterTurnRelease, afterFinishingRead func()

func holdTurnLock(dir string) bool {
	held, err := acquireTurnLock(dir)
	turnLockHeld = held
	return err == nil
}

func publishExit(dir, tmp string) (result error) {
	held := turnLockHeld
	if held == nil {
		return errors.New("runner: exit publisher does not hold the turn lock")
	}
	defer func() {
		releaseErr := held.Release()
		turnLockHeld = nil
		if result == nil {
			result = releaseErr
		}
		if afterTurnRelease != nil {
			afterTurnRelease()
		}
		if afterPublish != nil {
			afterPublish()
		}
	}()
	if drainStopWatcher != nil && drainStopWatcher() {
		_ = os.Remove(tmp)
		return errStoppedTurn
	}
	rec, err := Dir(dir).record()
	if err != nil || rec.StopKey != turnKey || rec.Abandoned {
		return errors.New("runner: exit publisher no longer owns the turn")
	}
	finishing := filepath.Join(dir, finishingName)
	if err := snapshot.WriteFileAtomic(finishing, []byte(turnKey), 0o600, false); err != nil {
		return err
	}
	if beforeExitRename != nil {
		beforeExitRename()
	}
	if err := os.Rename(tmp, filepath.Join(dir, "exit")); err != nil {
		return err
	}
	if afterExitRename != nil {
		afterExitRename()
	}
	if b, err := snapshot.ReadFile(finishing); err == nil && string(b) == turnKey {
		if afterFinishingRead != nil {
			afterFinishingRead()
		}
		if err := os.Remove(finishing); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
