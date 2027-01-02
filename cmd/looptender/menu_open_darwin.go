//go:build darwin

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func menuOpenRun(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME")}
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func menuOpenVerifyApp(ctx context.Context, app, program string) string {
	plist := filepath.Join(app, "Contents", "Info.plist")
	id, err := menuOpenRun(ctx, "/usr/bin/plutil", "-extract", "CFBundleIdentifier", "raw", "-o", "-", plist)
	if err != nil {
		return "the app has no readable Info.plist"
	}
	if id != menuOpenBundleID {
		return "the app has a different bundle identifier"
	}
	name, err := menuOpenRun(ctx, "/usr/bin/plutil", "-extract", "CFBundleExecutable", "raw", "-o", "-", plist)
	if err != nil || name != program {
		return "the app's Info.plist names a different program"
	}
	if _, err := menuOpenRun(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", app); err != nil {
		return "the app's signature does not verify"
	}
	return ""
}

func menuOpenDesktop(ctx context.Context) string {
	if menuOpenSSH(os.Environ()) || menuOpenChainSSH(systemPeerProcess{}, os.Getpid(), os.Getuid()) {
		return "a remote login"
	}
	manager, err := menuOpenRun(ctx, "/bin/launchctl", "managername")
	if err != nil || manager != "Aqua" {
		return "not the desktop session"
	}
	info, err := os.Stat("/dev/console")
	if err != nil {
		return "the console user could not be read"
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Getuid() {
		return "another user is at the screen"
	}
	return ""
}

func menuOpenLaunch(ctx context.Context, app string, forAgent bool) error {
	if !filepath.IsAbs(app) {
		return errors.New("the menu app path is not absolute")
	}
	_, err := menuOpenRun(ctx, "/usr/bin/open", menuOpenLaunchArguments(app, forAgent)...)
	return err
}
