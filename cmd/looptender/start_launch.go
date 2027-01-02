package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const backgroundLaunchEnv = "LOOPTENDER_BACKGROUND_LAUNCH"

const launchLabelEnv = "LOOPTENDER_LAUNCHD_LABEL"

const launchJobName = "launch-job.json"

type launchPlan struct {
	Kind   string
	Label  string
	Target string
	Argv   []string
	Files  map[string][]byte
}

func backgroundLaunch(goos string, lookPath func(string) (string, error), label string, child []string, uid int, stateDir string) (launchPlan, bool) {
	switch goos {
	case "darwin":
		p, err := lookPath("launchctl")
		if err != nil {
			return launchPlan{}, false
		}
		target := fmt.Sprintf("user/%d/%s", uid, label)
		plist := filepath.Join(stateDir, "launch-"+label+".plist")
		script := filepath.Join(stateDir, "launch-"+label+".sh")
		quoted := make([]string, len(child))
		for i, a := range child {
			quoted[i] = launchQuote(a)
		}
		body := "#!/bin/sh\n# looptender: the launchd job " + label + ". It runs the daemon, then removes this job and its files, however the daemon ended.\n" +
			strings.Join(quoted, " ") + "\n" +
			"rm -f " + launchQuote(plist) + " " + launchQuote(script) + "\n" +
			"exec " + launchQuote(p) + " bootout " + launchQuote(target) + "\n"
		return launchPlan{Kind: "launchd", Label: label, Target: target, Argv: []string{p, "bootstrap", fmt.Sprintf("user/%d", uid), plist},
			Files: map[string][]byte{script: []byte(body), plist: launchPlist(label, script)}}, true
	case "linux":
		p, err := lookPath("systemd-run")
		if err != nil {
			return launchPlan{}, false
		}
		return launchPlan{Kind: "systemd", Label: label, Argv: append([]string{p, "--user", "--unit", label, "--collect", "--quiet", "--"}, child...)}, true
	}
	return launchPlan{}, false
}

func launchQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func launchPlist(label, script string) []byte {
	esc := func(v string) string {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(v))
		return b.String()
	}
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>` + esc(label) + `</string>
<key>ProgramArguments</key><array><string>/bin/sh</string><string>` + esc(script) + `</string></array>
<key>LimitLoadToSessionType</key><string>Background</string>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><false/>
<key>StandardOutPath</key><string>/dev/null</string>
<key>StandardErrorPath</key><string>/dev/null</string>
</dict></plist>
`)
}

func launchLabel(goos, stateDir string) string {
	sum := sha256.Sum256([]byte(stateDir))
	var r [3]byte
	_, _ = rand.Read(r[:])
	if goos == "linux" {
		return "looptender-" + hex.EncodeToString(sum[:6]) + "-" + hex.EncodeToString(r[:])
	}
	return "dev.looptender.loop." + hex.EncodeToString(sum[:6]) + "." + hex.EncodeToString(r[:])
}

type studioCoordinatorLaunchKey struct{}

func withStudioCoordinatorLaunch(ctx context.Context) context.Context {
	return context.WithValue(ctx, studioCoordinatorLaunchKey{}, true)
}

func studioCoordinatorLaunchRun(ctx context.Context) bool {
	asked, _ := ctx.Value(studioCoordinatorLaunchKey{}).(bool)
	return asked
}

func agreementFromOf(ctx context.Context) string {
	if studioCoordinatorLaunchRun(ctx) {
		return agreementFromStudio
	}
	return agreementFromTerminal
}

func startHandsOffToService(ctx context.Context, getenv func(string) string) bool {
	if getenv(backgroundLaunchEnv) == "child" {
		return false
	}
	return studioCoordinatorLaunchRun(ctx) || getenv("BB_THREAD_ID") != ""
}

var launchLookPath = exec.LookPath

func startLaunched(e env, executable, path string, cfg *config.Config, allowShare bool) (code int, ok bool) {
	stateDir := cfg.Loop.StateDir
	if !startHandsOffToService(e.ctx, os.Getenv) {
		return 0, false
	}
	dir, err := os.MkdirTemp(stateDir, ".launch-")
	if err != nil {
		return 0, false
	}
	defer os.RemoveAll(dir)
	envFile, ackFile := filepath.Join(dir, "env.json"), filepath.Join(dir, "ack.json")
	label := launchLabel(runtime.GOOS, stateDir)
	child := []string{executable, "__start-background", "--launch-label", label, "--env-file", envFile, "--ack-file", ackFile, "-c", path}
	if allowShare {
		child = append(child, "--allow-second-loop")
	}
	if s := routineFlagString(suppliedRoutine(e.ctx)); s != "" {
		child = append(child, "--routine", s)
	}
	launchLock, err := acquireLaunchLock(e.ctx, stateDir)
	if errors.Is(err, lock.ErrHeld) {
		e.errf("start: another start of this loop is still launching; try again shortly")
		startNothingRan(e.ctx)
		return exitFailed, true
	}
	if err != nil {
		e.errf("start: could not take the launch lock: %v", err)
		startNothingRan(e.ctx)
		return exitFailed, true
	}
	defer launchLock.Release()
	if runtime.GOOS == "darwin" {
		clearStaleLaunches(stateDir, os.Getuid(), time.Now())
	}
	plan, found := backgroundLaunch(runtime.GOOS, launchLookPath, label, child, os.Getuid(), stateDir)
	if !found {
		return 0, false
	}
	again := []string{"start", "--background", "-c", path}
	if allowShare {
		again = append(again, "--allow-second-loop")
	}
	folders := agentWritableFolders(cfg)
	if err := launchPathError(folders, executable, again...); err != nil {
		e.errf("start refused, nothing changed: %v", err)
		startNothingRan(e.ctx)
		return exitFailed, true
	}
	folders.warnArguments(e, "start", cfg)
	if !folders.project {
		e.errf("start: warning: %s %s", serviceNoProject, serviceNoProjectFix)
	}
	for path, b := range plan.Files {
		if snapshot.WriteRegular(path, b, 0o600) != nil {
			removeLaunchFiles(plan)
			return 0, false
		}
	}
	vars, dropped := launchEnvironment(os.Environ(), reportEnvNames(cfg))
	b, _ := json.Marshal(vars)
	if snapshot.WriteRegular(envFile, b, 0o600) != nil {
		return 0, false
	}
	ctx, cancel := context.WithTimeout(e.ctx, launchAckWait)
	defer cancel()
	if out, err := exec.CommandContext(ctx, plan.Argv[0], plan.Argv[1:]...).CombinedOutput(); err != nil {
		removeLaunchFiles(plan)
		e.errf("start: warning: %s did not take the daemon (%s)", plan.Kind, strings.TrimSpace(clip(string(out), 200)))
		return 0, false
	}
	var reply startReply
	for {
		if b, err := snapshot.ReadFile(ackFile); err == nil && json.Unmarshal(b, &reply) == nil {
			break
		}
		if ctx.Err() != nil {
			removeLaunched(plan)
			e.errf("start: the daemon %s started did not acknowledge startup; its job was removed; inspect status before retrying", plan.Kind)
			return exitFailed, true
		}
		time.Sleep(25 * time.Millisecond)
	}
	if reply.Code != exitOK {
		e.errf("%s", reply.Message)
		startNothingRan(e.ctx)
		return reply.Code, true
	}
	if reply.PID <= 0 || reply.Control == "" {
		removeLaunched(plan)
		e.errf("start: invalid startup acknowledgement; its job was removed")
		return exitFailed, true
	}
	var secrets, tests []string
	for _, k := range dropped {
		if strings.HasPrefix(k, envvar.Prefix+"TEST_") || strings.HasPrefix(k, envvar.LegacyPrefix+"TEST_") {
			tests = append(tests, k)
		} else {
			secrets = append(secrets, k)
		}
	}
	if len(secrets) > 0 {
		e.errf("start: warning: the daemon does not get %s from this environment: they are named like credentials and this loop's report does not name them. Give a report its secret with secret_file in the configuration.", strings.Join(secrets, ", "))
	}
	if len(tests) > 0 {
		e.errf("start: warning: the daemon does not get %s from this environment: test switches are never passed to a supervisor.", strings.Join(tests, ", "))
	}
	if plan.Kind == "systemd" && !lingerOn() {
		e.errf("start: warning: lingering is off for this user, so the user's systemd, and this daemon with it, stops at logout. Run loginctl enable-linger, or looptender service install.")
	}
	return reportStartedBy(e, reply, plan), true
}

func reportEnvNames(cfg *config.Config) map[string]bool {
	out := map[string]bool{}
	r := cfg.Loop.Report
	if r == nil {
		return out
	}
	for _, n := range []string{r.URLEnv, r.SecretEnv, r.UserEnv} {
		if n == "" {
			continue
		}
		out[n] = true
		if rest, ok := strings.CutPrefix(n, envvar.Prefix); ok {
			out[envvar.LegacyPrefix+rest] = true
		}
	}
	return out
}

func lingerOn() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	u := os.Getenv("USER")
	if u == "" {
		return true
	}
	out, err := exec.CommandContext(ctx, "loginctl", "show-user", u, "-p", "Linger").Output()
	if err != nil {
		return true
	}
	return strings.TrimSpace(string(out)) != "Linger=no"
}

func removeLaunched(p launchPlan) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	switch p.Kind {
	case "launchd":
		_ = exec.CommandContext(ctx, p.Argv[0], "bootout", p.Target).Run()
		removeLaunchFiles(p)
	case "systemd":
		if sc, err := exec.LookPath("systemctl"); err == nil {
			_ = exec.CommandContext(ctx, sc, "--user", "stop", p.Label+".service").Run()
		}
	}
}

func removeLaunchFiles(p launchPlan) {
	for path := range p.Files {
		_ = os.Remove(path)
	}
}

func launchedChildArgs(args []string) (rest []string, ackFile string, err error) {
	var label, envFile string
	for len(args) >= 2 {
		switch args[0] {
		case "--launch-label":
			label = args[1]
		case "--env-file":
			envFile = args[1]
		case "--ack-file":
			ackFile = args[1]
		default:
			return args, ackFile, finishLaunchEnv(label, envFile)
		}
		args = args[2:]
	}
	return args, ackFile, finishLaunchEnv(label, envFile)
}

func finishLaunchEnv(label, envFile string) error {
	if envFile == "" {
		return nil
	}
	b, err := snapshot.ReadFile(envFile)
	_ = os.Remove(envFile)
	var vars []string
	if err == nil {
		err = json.Unmarshal(b, &vars)
	}
	if err != nil {
		return errors.New("start: the launch environment is gone; this job was started again by its service manager and does not run")
	}
	applyLaunchEnv(vars)
	if label != "" {
		os.Setenv(launchLabelEnv, label)
	}
	return nil
}

var applyLaunchEnv = func(vars []string) {
	os.Clearenv()
	for _, kv := range vars {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			os.Setenv(k, v)
		}
	}
}

func writeAck(path string, r startReply) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := snapshot.WriteRegular(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func reportStartedBy(e env, reply startReply, plan launchPlan) int {
	if reply.ReferenceUnavailable {
		e.errf("%s", registryPublicationWarning)
	}
	if _, asJSON := e.stdout.(*startJSONWriter); asJSON {
		_ = json.NewEncoder(e.stdout).Encode(startJSON{SchemaVersion: 1, Outcome: "started", PID: reply.PID, Control: reply.Control, ReferenceUnavailable: reply.ReferenceUnavailable, Launch: plan.Kind, Job: plan.Label})
		return exitOK
	}
	stop := launchStopCommand(plan.Kind, plan.Label, plan.Target)
	fmt.Fprintf(e.stdout, "started background daemon (PID %d) as a %s job, so it keeps running when BB quits; control: %s\nUse status to inspect, pause to hold, or stop to stop the agent. End the daemon with %s or by terminating its PID. No service was installed.\n", reply.PID, plan.Kind, reply.Control, stop)
	return exitOK
}

func childLaunchWarning(e env) {
	if os.Getenv("BB_THREAD_ID") == "" || os.Getenv(backgroundLaunchEnv) == "child" {
		return
	}
	if runtime.GOOS == "windows" {
		e.errf("start: warning: started inside a BB thread; on Windows it is not known whether this daemon keeps running when BB quits. Start it from a terminal outside BB to be sure.")
		return
	}
	e.errf("start: warning: started inside a BB thread as its child, so it stops when BB quits. To keep supervision across BB restarts, run looptender service install.")
}

func launchEnvironment(env []string, report map[string]bool) (out, dropped []string) {
	keep := map[string]bool{"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "SHELL": true, "TMPDIR": true, "TZ": true, "LANG": true,
		"XDG_CONFIG_HOME": true, "XDG_STATE_HOME": true, "XDG_DATA_HOME": true, "XDG_CACHE_HOME": true, "XDG_RUNTIME_DIR": true,
		"CLAUDE_CONFIG_DIR": true, "CODEX_HOME": true}
	out = []string{}
	for _, kv := range env {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		ours := strings.HasPrefix(k, envvar.Prefix) || strings.HasPrefix(k, envvar.LegacyPrefix)
		test := strings.HasPrefix(k, envvar.Prefix+"TEST_") || strings.HasPrefix(k, envvar.LegacyPrefix+"TEST_")
		switch {
		case test:
			dropped = append(dropped, k)
		case keep[k] || strings.HasPrefix(k, "LC_") || report[k]:
			out = append(out, kv)
		case ours && !launchSecretName(k):
			out = append(out, kv)
		case ours:
			dropped = append(dropped, k)
		}
	}
	return out, dropped
}

func launchSecretName(k string) bool {
	for _, w := range []string{"TOKEN", "SECRET", "KEY", "PASSWORD", "PASS", "WEBHOOK", "AUTH", "CREDENTIAL", "COOKIE"} {
		if strings.Contains(k, w) {
			return true
		}
	}
	return false
}

type launchJob struct {
	Kind   string    `json:"kind"`
	Label  string    `json:"label"`
	Target string    `json:"target,omitempty"`
	Since  time.Time `json:"since"`
}

func recordLaunchJob(stateDir string) func() {
	label := os.Getenv(launchLabelEnv)
	if label == "" {
		return func() {}
	}
	j := launchJob{Kind: "launchd", Label: label, Target: fmt.Sprintf("user/%d/%s", os.Getuid(), label), Since: time.Now().UTC()}
	if runtime.GOOS == "linux" {
		j.Kind, j.Target = "systemd", ""
	}
	b, _ := json.Marshal(j)
	path := filepath.Join(stateDir, launchJobName)
	if snapshot.WriteRegular(path, append(b, '\n'), 0o600) != nil {
		return func() {}
	}
	return func() { _ = os.Remove(path) }
}

func readLaunchJob(stateDir string) *launchJob {
	j := readLaunchJobRecord(stateDir)
	if j == nil || !launchJobRunning(*j) {
		return nil
	}
	return j
}

var launchctlPrint = func(target string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	p, err := exec.LookPath("launchctl")
	if err != nil {
		return "", false
	}
	out, err := exec.CommandContext(ctx, p, "print", target).Output()
	return string(out), err == nil
}

var launchdPIDLine = regexp.MustCompile(`(?m)^\s*pid = ([0-9]+)\s*$`)

func launchdPID(out string) int {
	m := launchdPIDLine.FindStringSubmatch(out)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

var launchJobRunning = func(j launchJob) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	switch j.Kind {
	case "launchd":
		if j.Target == "" {
			return false
		}
		out, ok := launchctlPrint(j.Target)
		return ok && launchdPID(out) > 0
	case "systemd":
		p, err := exec.LookPath("systemctl")
		return err == nil && exec.CommandContext(ctx, p, "--user", "is-active", "--quiet", j.Label+".service").Run() == nil
	}
	return false
}

func readLaunchJobRecord(stateDir string) *launchJob {
	b, err := snapshot.ReadFile(filepath.Join(stateDir, launchJobName))
	if err != nil || len(b) > 4096 {
		return nil
	}
	var j launchJob
	if json.Unmarshal(b, &j) != nil || j.Label == "" {
		return nil
	}
	return &j
}

func launchStopCommand(kind, label, target string) string {
	if kind == "systemd" {
		return "systemctl --user stop " + label + ".service"
	}
	return "launchctl bootout " + target
}

func clearStaleLaunches(stateDir string, uid int, now time.Time) {
	l, err := lock.AcquireNamed(stateDir, lock.Daemon)
	if err != nil {
		return
	}
	defer l.Release()
	clearStaleLaunchesUnderDaemonLock(stateDir, uid, now)
}

func clearStaleLaunchesUnderDaemonLock(stateDir string, uid int, now time.Time) {
	labels := map[string]bool{}
	plists, _ := filepath.Glob(filepath.Join(stateDir, "launch-dev.looptender.loop.*.plist"))
	scripts, _ := filepath.Glob(filepath.Join(stateDir, "launch-dev.looptender.loop.*.sh"))
	for _, f := range append(plists, scripts...) {
		name := strings.TrimPrefix(filepath.Base(f), "launch-")
		labels[strings.TrimSuffix(strings.TrimSuffix(name, ".plist"), ".sh")] = true
	}
	if j := readLaunchJobRecord(stateDir); j != nil && j.Kind == "launchd" {
		labels[j.Label] = true
	}
	for label := range labels {
		if !launchJobLabelFor(stateDir, label) {
			continue
		}
		files := []string{filepath.Join(stateDir, "launch-"+label+".plist"), filepath.Join(stateDir, "launch-"+label+".sh")}
		young := false
		for _, f := range files {
			if st, err := os.Lstat(f); err == nil && now.Sub(st.ModTime()) < launchAckWait {
				young = true
			}
		}
		if young {
			continue
		}
		target := fmt.Sprintf("user/%d/%s", uid, label)
		out, registered := launchctlPrint(target)
		if registered && !launchdNotRunning(out) {
			continue
		}
		if registered {
			launchctlBootout(target)
		}
		for _, f := range files {
			removeInside(stateDir, f)
		}
		if j := readLaunchJobRecord(stateDir); j != nil && j.Label == label {
			removeInside(stateDir, filepath.Join(stateDir, launchJobName))
		}
	}
}

const launchAckWait = 30 * time.Second

var launchJobLabel = regexp.MustCompile(`^dev\.looptender\.loop\.([0-9a-f]{12})\.[0-9a-f]{6}$`)

func launchJobLabelFor(stateDir, label string) bool {
	m := launchJobLabel.FindStringSubmatch(label)
	if m == nil {
		return false
	}
	sum := sha256.Sum256([]byte(stateDir))
	return m[1] == hex.EncodeToString(sum[:6])
}

func removeInside(dir, path string) {
	clean := filepath.Clean(path)
	if filepath.Dir(clean) != filepath.Clean(dir) {
		return
	}
	if st, err := os.Lstat(clean); err != nil || st.IsDir() {
		return
	}
	_ = os.Remove(clean)
}

var launchdStateLine = regexp.MustCompile(`(?m)^\s*state = (.+?)\s*$`)

func launchdNotRunning(out string) bool {
	m := launchdStateLine.FindStringSubmatch(out)
	return m != nil && m[1] == "not running" && launchdPID(out) == 0
}

var launchctlBootout = func(target string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if p, err := exec.LookPath("launchctl"); err == nil {
		_ = exec.CommandContext(ctx, p, "bootout", target).Run()
	}
}

func acquireLaunchLock(ctx context.Context, stateDir string) (*lock.Lock, error) {
	deadline := time.Now().Add(launchAckWait + 5*time.Second)
	for {
		l, err := lock.AcquireNamed(stateDir, lock.Launch)
		if err == nil || !errors.Is(err, lock.ErrHeld) || time.Now().After(deadline) || ctx.Err() != nil {
			return l, err
		}
		time.Sleep(100 * time.Millisecond)
	}
}
