package live

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/looptender/looptender/tools/networkcut/cut"
)

const (
	Provider = "claude-code"

	quick     = 30 * time.Second
	slow      = 2 * time.Minute
	modelWait = 30 * time.Second
	keepSudo  = 50 * time.Second
	shutdowns = 10
	stops     = 3

	checkReached = "The connectivity check reached "
)

var finished = []string{"idle", "error"}

var Signals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}

func Notify(parent context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(parent, Signals...)
}

var Markers = []string{"BB_THREAD_ID", "LOOPTENDER_SUPERVISED_LOOP", "KEEPGOING_SUPERVISED_LOOP"}

type Exec func(timeout time.Duration, name string, args ...string) (string, error)

type Attach func(ctx context.Context, name string, args ...string) error

type Host struct {
	Exec       Exec
	Attach     Attach
	System     cut.System
	Paths      cut.Paths
	Lookup     func(string) (string, bool)
	Clock      func() time.Time
	Pause      func(ctx context.Context, d time.Duration) error
	Looptender string
	BB         string
	Claude     string
	Git        string
	Sudo       string
	Self       string
	Model      string

	once   sync.Once
	done   chan struct{}
	ticket bool
}

func NewHost(c cut.Cutter, self, looptender, bb, model string) *Host {
	return &Host{Exec: run, Attach: attach, System: c.System, Paths: c.Paths, Lookup: os.LookupEnv, Clock: time.Now, Pause: pause,
		Looptender: looptender, BB: bb, Claude: "claude", Git: "git", Sudo: "sudo", Self: self, Model: model, done: make(chan struct{})}
}

func run(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	detach(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil {
		if tail := strings.TrimSpace(stderr.String()); tail != "" {
			err = fmt.Errorf("%w: %s", err, tail[max(0, len(tail)-300):])
		}
	}
	return stdout.String(), err
}

func attach(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

func pause(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (h *Host) Close() {
	h.once.Do(func() {
		close(h.done)
		if h.ticket {
			h.Exec(quick, h.Sudo, "-k")
		}
	})
}

func (h *Host) Now() time.Time { return h.Clock() }

func (h *Host) Sleep(ctx context.Context, d time.Duration) error { return h.Pause(ctx, d) }

func (h *Host) Virtual() bool {
	virtual, err := h.System.Virtual()
	return err == nil && virtual
}

func (h *Host) Supervised() string {
	for _, name := range Markers {
		if _, set := h.Lookup(name); set {
			return name
		}
	}
	return ""
}

func (h *Host) ok(name string, args ...string) bool {
	_, err := h.Exec(quick, name, args...)
	return err == nil
}

func (h *Host) Missing(legs []Leg) []string {
	var missing []string
	need := 1
	for _, l := range legs {
		need = max(need, 1+l.Judge.Lanes)
	}
	if !h.ok(h.Looptender, "version") {
		missing = append(missing, fmt.Sprintf("Looptender does not run as %q: pass --looptender FILE.", h.Looptender))
	}
	if !h.ok("/usr/bin/xcrun", "--find", "git") {
		missing = append(missing, "Apple's developer tools (Git) are not installed: run xcode-select --install.")
	}
	if !h.ok(h.Claude, "auth", "status") {
		missing = append(missing, "Claude Code is not signed in: run claude and sign in.")
	}
	if !h.ok(h.BB, "provider", "list", "--json") {
		missing = append(missing, "BB does not answer: start bb-app in its own Terminal window, or pass --bb FILE.")
	} else {
		if line := h.modelOffered(); line != "" {
			missing = append(missing, line)
		}
		if line := h.roomFor(need); line != "" {
			missing = append(missing, line)
		}
	}
	if _, err := os.Lstat(h.Paths.Allow); err != nil {
		missing = append(missing, "This machine is not marked as one whose network may be cut: a person runs sudo networkcut allow.")
	}
	if !h.ok("/usr/bin/pgrep", "-x", "caffeinate") {
		missing = append(missing, "This machine may go to sleep during a leg: run caffeinate -dims in its own Terminal window.")
	}
	if len(missing) > 0 {
		return missing
	}
	fmt.Fprintln(os.Stderr, "The cut needs an administrator. Type this machine's password if asked.")
	if err := h.Attach(context.Background(), h.Sudo, "-v"); err != nil {
		return []string{"No administrator rights: the cut needs this machine's password once."}
	}
	h.ticket = true
	go h.keepRights()
	if _, err := h.Exec(quick, h.Sudo, "-n", h.Self, "allowed"); err != nil {
		return []string{fmt.Sprintf("The cut is not allowed on this machine (%v): a person runs sudo networkcut allow in the machine itself, not in a copy of it.", err)}
	}
	if out, err := h.Exec(quick, h.Sudo, "-n", h.Self, "status"); err != nil || !strings.HasPrefix(out, "No cut is active") {
		return []string{"A cut is already active or its state cannot be read: run sudo networkcut stop."}
	}
	return nil
}

func (h *Host) keepRights() {
	t := time.NewTicker(keepSudo)
	defer t.Stop()
	for {
		select {
		case <-h.done:
			return
		case <-t.C:
			h.Exec(quick, h.Sudo, "-n", "-v")
		}
	}
}

func (h *Host) modelOffered() string {
	out, err := h.Exec(quick, h.BB, "provider", "models", Provider, "--json")
	var models []struct {
		ID string `json:"id"`
	}
	if err == nil && json.Unmarshal([]byte(out), &models) == nil {
		for _, m := range models {
			if m.ID == h.Model {
				return ""
			}
		}
	}
	return fmt.Sprintf("BB does not offer the model %s for Claude Code: pass a --model that `bb provider models %s` lists.", h.Model, Provider)
}

func (h *Host) roomFor(need int) string {
	out, err := h.Exec(quick, h.BB, "concurrency-limit", "status", "--json")
	var limits struct {
		GlobalLimit *int `json:"globalLimit"`
		Hosts       []struct {
			EffectiveLimit *int `json:"effectiveLimit"`
		} `json:"hosts"`
	}
	if err != nil || json.Unmarshal([]byte(out), &limits) != nil {
		return "BB did not say how many threads it runs at once (bb concurrency-limit status)."
	}
	room := -1
	for _, host := range limits.Hosts {
		if host.EffectiveLimit != nil && (room < 0 || *host.EffectiveLimit < room) {
			room = *host.EffectiveLimit
		}
	}
	if limits.GlobalLimit != nil && (room < 0 || *limits.GlobalLimit < room) {
		room = *limits.GlobalLimit
	}
	out, err = h.Exec(quick, h.BB, "thread", "list", "--include-hidden", "--json")
	var threads []struct {
		Status string `json:"status"`
	}
	if err != nil || json.Unmarshal([]byte(out), &threads) != nil {
		return "BB did not list its threads (bb thread list)."
	}
	working := 0
	for _, t := range threads {
		if t.Status == "active" {
			working++
		}
	}
	if room >= 0 && room-working < need {
		return fmt.Sprintf("BB can start %d more threads at once and a leg needs %d: it runs at most %d and %d are working. Stop those threads or raise the limit in BB.", max(0, room-working), need, room, working)
	}
	if room < 0 && working > 0 {
		return fmt.Sprintf("%d other BB threads are working: stop them, so a leg's threads are the only ones.", working)
	}
	return ""
}

func (h *Host) Versions() string {
	var b strings.Builder
	line := func(label string, name string, args ...string) {
		out, err := h.Exec(quick, name, args...)
		if err != nil {
			out = "unknown (" + err.Error() + ")"
		}
		fmt.Fprintf(&b, "%s: %s\n", label, strings.Join(strings.Fields(out), " "))
	}
	line("looptender", h.Looptender, "version")
	line("bb", h.BB, "--version")
	line("claude", h.Claude, "--version")
	line("git", h.Git, "--version")
	line("macos", "/usr/bin/sw_vers", "-productVersion")
	fmt.Fprintf(&b, "model: %s\n", h.Model)
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" || s.Key == "vcs.modified" {
				fmt.Fprintf(&b, "networkcut %s: %s\n", s.Key, s.Value)
			}
		}
	}
	fmt.Fprintf(&b, "sha256 networkcut: %s\n", checksum(h.Self))
	fmt.Fprintf(&b, "sha256 looptender: %s\n", checksum(h.Looptender))
	return b.String()
}

func checksum(path string) string {
	if found, err := exec.LookPath(path); err == nil {
		path = found
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return "unknown"
	}
	return fmt.Sprintf("%x", sha256.Sum256(body))
}

func (h *Host) Cut(limit time.Duration) error {
	_, err := h.Exec(quick, h.Sudo, "-n", h.Self, "cut", "--minutes", strconv.Itoa(int(limit/time.Minute)))
	return err
}

func (h *Host) Restore() error {
	if _, err := h.Exec(quick, h.Sudo, "-n", h.Self, "stop"); err == nil {
		return nil
	}
	return h.Attach(context.Background(), h.Sudo, h.Self, "stop")
}

func (h *Host) Cuts() ([]byte, error) { return os.ReadFile(h.Paths.Log) }

func (h *Host) Open(leg Leg, dir string) Session {
	return &session{h: h, leg: leg, dir: dir}
}

type session struct {
	h       *Host
	leg     Leg
	dir     string
	project string
	thread  string
	config  string
	lanes   []string
	loop    bool
}

func (s *session) root() string { return filepath.Join(s.dir, "project") }

func (s *session) log(text string) {
	f, err := os.OpenFile(filepath.Join(s.dir, "setup.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintln(f, text)
}

func (s *session) step(what string, timeout time.Duration, name string, args ...string) (string, error) {
	out, err := s.h.Exec(timeout, name, args...)
	s.log(what + "\n" + out)
	if err != nil {
		return out, fmt.Errorf("%s: %w", what, err)
	}
	return out, nil
}

func identifier(out string) string {
	var v struct {
		ID      string `json:"id"`
		Project struct {
			ID string `json:"id"`
		} `json:"project"`
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if json.Unmarshal([]byte(out), &v) != nil {
		return ""
	}
	for _, id := range []string{v.ID, v.Project.ID, v.Thread.ID} {
		if id != "" {
			return id
		}
	}
	return ""
}

func (s *session) spawn(title string, extra ...string) (string, error) {
	args := append([]string{"thread", "spawn", "--project", s.project}, extra...)
	args = append(args, "--environment", s.root(), "--provider", Provider, "--model", s.h.Model, "--permission-mode", "full",
		"--title", title, "--prompt", s.leg.Task, "--json")
	out, err := s.step("BB did not start "+title, slow, s.h.BB, args...)
	if err != nil {
		return "", err
	}
	id := identifier(out)
	if id == "" {
		return "", fmt.Errorf("BB did not say which thread it started for %s", title)
	}
	return id, nil
}

func (s *session) Start(ctx context.Context) error {
	h := s.h
	if err := os.MkdirAll(s.root(), 0o700); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := s.step("the scratch repository could not be created", quick, h.Git, "-C", s.root(), "init", "-q"); err != nil {
		return err
	}
	if _, err := s.step("the scratch repository could not be created", quick, h.Git, "-C", s.root(), "-c", "user.name=Example", "-c", "user.email=example@example.com",
		"commit", "-q", "--allow-empty", "-m", "test: initialize fictional project"); err != nil {
		return err
	}
	out, err := s.step("BB did not create a project", slow, h.BB, "project", "create", "--name", "cut-"+s.leg.Name, "--root", s.root(), "--json")
	if err != nil {
		return err
	}
	if s.project = identifier(out); s.project == "" {
		return errors.New("BB did not say which project it created")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.thread, err = s.spawn("Network cut " + s.leg.Name); err != nil {
		return err
	}
	if err := s.rightModel(s.thread); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	loop := filepath.Join(s.dir, "loop")
	if _, err := s.step("looptender init failed", slow, h.Looptender, "init", "--non-interactive", "--name", "cut-"+s.leg.Name, "--agent", "bb", "--thread", s.thread,
		"--provider", Provider, "--project", s.root(), "--directory", loop, "--max-sends", strconv.Itoa(MaxSends),
		"--interval", fmt.Sprintf("%ds", int(Interval/time.Second)), "--no-idle-spacing",
		"--task", "Follow the instructions already in this conversation. Change no file."); err != nil {
		return err
	}
	s.config = filepath.Join(loop, "looptender.yaml")
	if s.leg.Judge.RetryLanes {
		text, err := os.ReadFile(s.config)
		if err != nil {
			return err
		}
		edited, err := RetryLanes(string(text))
		if err != nil {
			return err
		}
		if err := os.WriteFile(s.config, []byte(edited), 0o600); err != nil {
			return err
		}
	}
	if _, err := s.step("the loop's configuration is not valid", quick, h.Looptender, "validate", "-c", s.config); err != nil {
		return err
	}
	report, _ := h.Exec(slow, h.Looptender, "doctor", "-c", s.config, "--json")
	os.WriteFile(filepath.Join(s.dir, "doctor.json"), []byte(report), 0o600)
	if !networkCheckOK([]byte(report)) {
		return errors.New("looptender doctor does not report that the connectivity check (network.check) is on and reached its target")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.loop = true
	_, err = s.step("the supervisor did not start", slow, h.Looptender, "start", "--background", "-c", s.config)
	return err
}

func networkCheckOK(report []byte) bool {
	var v any
	if json.Unmarshal(report, &v) != nil {
		return false
	}
	var find func(any) bool
	find = func(v any) bool {
		switch v := v.(type) {
		case map[string]any:
			if v["id"] == "network.check" {
				message, _ := v["message"].(string)
				return v["status"] == "ok" && strings.HasPrefix(message, checkReached)
			}
			for _, child := range v {
				if find(child) {
					return true
				}
			}
		case []any:
			for _, child := range v {
				if find(child) {
					return true
				}
			}
		}
		return false
	}
	return find(v)
}

var bbBlock = regexp.MustCompile(`(?m)^( +)bb:[ \t]*\n( +)`)

func RetryLanes(config string) (string, error) {
	if regexp.MustCompile(`(?m)^\s+children:`).MatchString(config) {
		return "", errors.New("the loop's configuration already has children settings")
	}
	at := bbBlock.FindStringSubmatchIndex(config)
	if at == nil {
		return "", errors.New("the loop's configuration has no block-style bb settings")
	}
	indent := config[at[4]:at[5]]
	return config[:at[4]] + indent + "children: {retry_errored: true}\n" + config[at[4]:], nil
}

type shown struct {
	Thread struct {
		Status string `json:"status"`
	} `json:"thread"`
	ExecutionOptions struct {
		Model string `json:"model"`
	} `json:"executionOptions"`
}

func (s *session) show(id string) (shown, error) {
	var v shown
	out, err := s.h.Exec(quick, s.h.BB, "thread", "show", id, "--json")
	if err != nil {
		return v, err
	}
	return v, json.Unmarshal([]byte(out), &v)
}

func (s *session) rightModel(id string) error {
	for waited := time.Duration(0); ; waited += Poll {
		v, err := s.show(id)
		switch {
		case err == nil && v.ExecutionOptions.Model == s.h.Model:
			return nil
		case err == nil && v.ExecutionOptions.Model != "":
			return fmt.Errorf("a thread uses the model %s, not %s", v.ExecutionOptions.Model, s.h.Model)
		case waited >= modelWait:
			return fmt.Errorf("BB did not say which model a thread uses within %s", modelWait)
		}
		if err := s.h.Pause(context.Background(), Poll); err != nil {
			return err
		}
	}
}

func (s *session) StartLane(ctx context.Context, n int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := s.spawn(fmt.Sprintf("Network cut %s lane %d", s.leg.Name, n), "--parent-thread", s.thread); err != nil {
		return err
	}
	return nil
}

func (s *session) listed() ([]string, error) {
	out, err := s.h.Exec(quick, s.h.BB, "thread", "list", "--parent-thread", s.thread, "--include-hidden", "--json")
	if err != nil {
		return nil, err
	}
	var lanes []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &lanes); err != nil {
		return nil, err
	}
	var ids []string
	for _, l := range lanes {
		ids = append(ids, l.ID)
	}
	return ids, nil
}

func (s *session) Threads() ([]Thread, error) {
	if s.thread == "" {
		return nil, nil
	}
	if ids, err := s.listed(); err == nil {
		s.lanes = ids
	}
	if len(s.lanes) > s.leg.Judge.Lanes {
		return nil, fmt.Errorf("BB lists %d lanes under the thread, not %d", len(s.lanes), s.leg.Judge.Lanes)
	}
	var threads []Thread
	for _, id := range append([]string{s.thread}, s.lanes...) {
		v, err := s.show(id)
		switch {
		case err != nil || v.Thread.Status == "":
			threads = append(threads, Thread{State: "unreadable"})
		case v.ExecutionOptions.Model != "" && v.ExecutionOptions.Model != s.h.Model:
			return nil, fmt.Errorf("a thread uses the model %s, not %s", v.ExecutionOptions.Model, s.h.Model)
		default:
			threads = append(threads, Thread{State: v.Thread.Status})
		}
	}
	return threads, nil
}

func (s *session) Status() ([]byte, error) {
	out, err := s.h.Exec(quick, s.h.Looptender, "status", "-c", s.config, "--json")
	return []byte(out), err
}

func (s *session) Runs() ([]byte, error) {
	raw, err := os.ReadFile(filepath.Join(s.dir, "loop", "state", "runs.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return raw, err
}

func (s *session) Reply(ctx context.Context, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if err := s.h.Attach(ctx, s.h.Looptender, "reply", "-c", s.config); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("none was typed within %s", limit)
		}
		return err
	}
	return nil
}

func (s *session) Control(verb string) error {
	_, err := s.h.Exec(quick, s.h.Looptender, verb, "-c", s.config)
	return err
}

func (s *session) Close() []string {
	var left []string
	h := s.h
	if s.loop {
		if _, err := h.Exec(quick, h.Looptender, "stop", "-c", s.config); err != nil {
			left = append(left, fmt.Sprintf("The loop did not accept a stop. Run: %s stop -c %s", h.Looptender, s.config))
		}
		ended := false
		for try := 0; try < shutdowns && !ended; try++ {
			if try > 0 {
				h.Pause(context.Background(), Poll)
			}
			_, err := h.Exec(quick, h.Looptender, "daemon-shutdown", "-c", s.config)
			ended = err == nil
		}
		if !ended {
			left = append(left, fmt.Sprintf("The supervisor did not end. Run: %s daemon-shutdown -c %s", h.Looptender, s.config))
		}
	}
	ids, unlisted := s.owned()
	if unlisted != "" {
		left = append(left, unlisted)
	}
	for _, id := range ids {
		if line := s.stop(id); line != "" {
			left = append(left, line)
		}
	}
	return left
}

func (s *session) owned() ([]string, string) {
	var ids []string
	add := func(more ...string) {
		for _, id := range more {
			if id != "" && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	add(s.thread)
	add(s.lanes...)
	if s.project == "" {
		return ids, ""
	}
	if s.thread != "" {
		if lanes, err := s.listed(); err == nil {
			add(lanes...)
		}
	}
	out, err := s.h.Exec(quick, s.h.BB, "thread", "list", "--project", s.project, "--include-hidden", "--json")
	var threads []struct {
		ID string `json:"id"`
	}
	if err != nil || json.Unmarshal([]byte(out), &threads) != nil {
		return ids, fmt.Sprintf("BB did not list the threads of the scratch project %s, so a thread that was still starting may be running. Look for it in BB and stop it.", s.project)
	}
	for _, t := range threads {
		add(t.ID)
	}
	return ids, ""
}

func (s *session) stop(id string) string {
	state := func() string {
		v, err := s.show(id)
		if err != nil || v.Thread.Status == "" {
			return "unreadable"
		}
		return v.Thread.Status
	}
	for try := 0; try < stops; try++ {
		if slices.Contains(finished, state()) {
			return ""
		}
		s.h.Exec(quick, s.h.BB, "thread", "stop", id)
		s.h.Pause(context.Background(), Poll)
	}
	last := state()
	if slices.Contains(finished, last) {
		return ""
	}
	return fmt.Sprintf("A thread still shows as %s after %d stops. Run: %s thread stop %s", last, stops, s.h.BB, id)
}
