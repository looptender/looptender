package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const (
	telegramPollerBuildFile = "poller-build.json"

	pollerCurrent = "running"
	pollerOlder   = "different_or_unknown"
	pollerStopped = "not_running"
	pollerUnknown = "unknown"
)

type telegramPollerBuild struct {
	PID       int       `json:"pid"`
	Version   string    `json:"version"`
	Digest    string    `json:"digest"`
	StartedAt time.Time `json:"startedAt"`
}

type telegramPollerView struct {
	State   string
	Version string
	Restart string
}

var (
	telegramPollerAlive     = pollerProcessAlive
	telegramInstalledDigest = realTelegramInstalledDigest
	telegramOwnDigest       = func() string { return processExecutableImage.Digest() }
)

func realTelegramInstalledDigest() string {
	p, err := launchExecutable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	sum, state := serviceBinaryDigest(context.Background(), p)
	if state != "available" {
		return ""
	}
	return hex.EncodeToString(sum[:])
}

func recordTelegramPollerBuild(dir string, now time.Time) func() {
	rec := telegramPollerBuild{PID: os.Getpid(), Version: version, Digest: telegramOwnDigest(), StartedAt: now.UTC()}
	b, err := json.Marshal(rec)
	if err != nil {
		return func() {}
	}
	path := filepath.Join(dir, telegramPollerBuildFile)
	if snapshot.WriteFileAtomic(path, append(b, '\n'), 0o600, false) != nil {
		return func() {}
	}
	return func() {
		if got, ok := readTelegramPollerBuild(dir); ok && got.PID == rec.PID && got.StartedAt.Equal(rec.StartedAt) {
			_ = os.Remove(path)
		}
	}
}

func readTelegramPollerBuild(dir string) (telegramPollerBuild, bool) {
	b, err := os.ReadFile(filepath.Join(dir, telegramPollerBuildFile))
	if err != nil || len(b) > 4096 {
		return telegramPollerBuild{}, false
	}
	var rec telegramPollerBuild
	if json.Unmarshal(b, &rec) != nil || rec.PID <= 0 {
		return telegramPollerBuild{}, false
	}
	return rec, true
}

func telegramPollerStatus(dir string) telegramPollerView {
	running, err := telegramPollerRunning(dir)
	switch {
	case err != nil:
		return telegramPollerView{State: pollerUnknown}
	case !running:
		return telegramPollerView{State: pollerStopped}
	}
	v := telegramPollerView{State: pollerOlder, Restart: telegramPollerRestart(dir)}
	rec, ok := readTelegramPollerBuild(dir)
	if !ok || !telegramPollerAlive(rec.PID) {
		return v
	}
	v.Version = rec.Version
	if installed := telegramInstalledDigest(); rec.Digest != "" && installed != "" && rec.Digest == installed {
		v.State, v.Restart = pollerCurrent, ""
	}
	return v
}

func telegramPollerRestart(dir string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	plan, err := telegramServiceFor(telegramServiceGOOS, home, telegramServiceUID(), "looptender", nil)
	if err != nil {
		return ""
	}
	body, err := os.ReadFile(plan.File)
	if err != nil {
		return ""
	}
	if plan.Kind == "systemd" {
		return "systemctl --user restart " + plan.Target
	}
	args := launchdProgramArguments(body)
	if len(args) > 0 && sameExecutable(args[0], telegramInstalledExecutable()) {
		return "launchctl kickstart -k user/$(id -u)/" + telegramServiceLabel
	}
	cmd := "looptender telegram service uninstall && looptender telegram service install"
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--dir" || args[i] == "--registry" {
			cmd += " " + args[i] + " " + shellQuote(args[i+1])
			i++
		}
	}
	return cmd
}

var telegramInstalledExecutable = func() string {
	p, err := launchExecutable()
	if err != nil {
		return ""
	}
	return p
}

func sameExecutable(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if r, err := filepath.EvalSymlinks(a); err == nil {
		a = r
	}
	if r, err := filepath.EvalSymlinks(b); err == nil {
		b = r
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

var launchdArgumentPattern = regexp.MustCompile(`<string>([^<]*)</string>`)

func launchdProgramArguments(body []byte) []string {
	text := string(body)
	start := strings.Index(text, "<key>ProgramArguments</key>")
	if start < 0 {
		return nil
	}
	rest := text[start:]
	open := strings.Index(rest, "<array>")
	end := strings.Index(rest, "</array>")
	if open < 0 || end < open {
		return nil
	}
	var args []string
	for _, m := range launchdArgumentPattern.FindAllStringSubmatch(rest[open:end], -1) {
		args = append(args, html.UnescapeString(m[1]))
	}
	return args
}

func telegramPollerOlderText(v telegramPollerView) string {
	what := "a poller from a different or unknown build is running"
	if v.Version != "" {
		what = "a poller from a different build from the installed one (" + strings.TrimSpace(v.Version) + ") is running"
	}
	if v.Restart != "" {
		return what + "; restart it on the installed build: " + v.Restart + " (if it runs in a terminal, stop it there first)"
	}
	return what + "; stop the looptender telegram poll in its terminal (Ctrl-C) and start it again"
}
