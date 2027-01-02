package main

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/userdir"
)

func menuPasswdHome(line, uid string, homeField, fields int) string {
	f := strings.Split(strings.TrimSpace(line), ":")
	if len(f) != fields || f[2] != uid || !filepath.IsAbs(f[homeField]) {
		return ""
	}
	return filepath.Clean(f[homeField])
}

func menuUserDatabase(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(out), "\n")
	return line
}

var menuUserHome = func() string {
	uid := strconv.Itoa(os.Getuid())
	switch runtime.GOOS {
	case "windows":
		return ""
	case "darwin":
		return menuPasswdHome(menuUserDatabase("/usr/bin/id", "-P", uid), uid, 8, 10)
	}
	if f, err := os.Open("/etc/passwd"); err == nil {
		defer f.Close()
		lines := bufio.NewScanner(f)
		for lines.Scan() {
			if home := menuPasswdHome(lines.Text(), uid, 5, 7); home != "" {
				return home
			}
		}
	}
	return menuPasswdHome(menuUserDatabase("/usr/bin/getent", "passwd", uid), uid, 5, 7)
}

func menuOwnBases(home, goos string) (state, config string) {
	if goos == "darwin" {
		support := filepath.Join(home, "Library", "Application Support")
		return support, support
	}
	return filepath.Join(home, ".local", "state"), filepath.Join(home, ".config")
}

func menuOwnDir() string {
	if runtime.GOOS == "windows" {
		return panelClientsDir("")
	}
	home := menuUserHome()
	if home == "" {
		return ""
	}
	state, config := menuOwnBases(home, runtime.GOOS)
	name, other := userdir.NameIn(config, state), userdir.LegacyName
	if name == userdir.LegacyName {
		other = userdir.Name
	}
	running := func(dir string) bool {
		held, err := lock.Held(dir, panelServerLock)
		return err == nil && held
	}
	own, earlier := filepath.Join(state, name, "panel"), filepath.Join(state, other, "panel")
	if running(earlier) && !running(own) {
		return earlier
	}
	return own
}
