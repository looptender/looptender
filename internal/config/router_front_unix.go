//go:build unix

package config

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/router/channel"
	"github.com/looptender/looptender/internal/router/pointer"
)

type routerPointerState struct {
	Entries map[string]struct {
		Path   string `json:"path"`
		Record struct {
			Kind      string `json:"kind"`
			BaseURL   string `json:"baseUrl"`
			Unpointed bool   `json:"unpointed"`
		} `json:"record"`
	} `json:"entries"`
}

func routerFrontFor(settings os.FileInfo, baseURL string) billing.RouterFront {
	dir, err := RouterStateDir()
	if err != nil {
		return billing.RouterStateUnread
	}
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return billing.NotRouterFront
	}
	if _, err := channel.CheckDirectory(dir); err != nil {
		return billing.RouterStateUnread
	}
	path := filepath.Join(dir, routerPointerStateName)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return billing.NotRouterFront
	}
	if err != nil || !privateRegularFile(info) {
		return billing.RouterStateUnread
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return billing.RouterStateUnread
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !privateRegularFile(opened) || !os.SameFile(info, opened) {
		return billing.RouterStateUnread
	}
	raw, err := io.ReadAll(io.LimitReader(f, routerPointerStateLimit+1))
	if err != nil || len(raw) > routerPointerStateLimit {
		return billing.RouterStateUnread
	}
	var st routerPointerState
	if json.Unmarshal(raw, &st) != nil {
		return billing.RouterStateUnread
	}
	for _, e := range st.Entries {
		if e.Record.Unpointed || e.Record.Kind == pointer.KindCodex || !sameURL(e.Record.BaseURL, baseURL) {
			continue
		}
		if info, err := os.Stat(e.Path); err == nil && os.SameFile(info, settings) {
			return billing.IsRouterFront
		}
	}
	return billing.NotRouterFront
}

func privateRegularFile(info os.FileInfo) bool {
	sys, ok := info.Sys().(*syscall.Stat_t)
	return info.Mode().IsRegular() && info.Mode().Perm()&0o077 == 0 && ok && int(sys.Uid) == os.Getuid()
}

func sameURL(a, b string) bool {
	norm := func(s string) string { return strings.TrimRight(strings.TrimSpace(s), "/") }
	return norm(a) != "" && norm(a) == norm(b)
}
